// Package rpclib provides JSON-RPC 2.0 client and server implementations
package rpclib

import (
	"bytes"         // For creating byte buffers for HTTP requests
	"context"       // For context handling in HTTP requests
	"encoding/json" // For JSON marshaling/unmarshaling
	"errors"        // For creating error values
	"fmt"           // For string formatting
	"net/http"      // For HTTP client functionality
	"reflect"       // For runtime reflection to create dynamic function calls
	"sync/atomic"   // For thread-safe counter operations
)

// Global reflection types used throughout the client
var (
	// errorType holds the reflection type of error interface for type checking
	errorType = reflect.TypeOf(new(error)).Elem()
	// contextType holds the reflection type of context.Context for parameter detection
	contextType = reflect.TypeOf(new(context.Context)).Elem()
)

// ErrClient is an error which occurred on the client side the library
type ErrClient struct {
	err error // Wraps the underlying error
}

// Error implements the error interface for ErrClient
func (e *ErrClient) Error() string {
	return fmt.Sprintf("RPC client error: %s", e.err)
}

// Unwrap unwraps the actual error (Go 1.13+ error unwrapping)
func (e *ErrClient) Unwrap(err error) error {
	return e.err // Returns the wrapped error
}

// result is a custom type that wraps reflect.Value for JSON unmarshaling
type result reflect.Value

// UnmarshalJSON implements json.Unmarshaler for result type
// This allows JSON to be unmarshaled directly into the reflected value
func (r *result) UnmarshalJSON(raw []byte) error {
	// Convert back to reflect.Value and unmarshal JSON into the actual interface
	return json.Unmarshal(raw, reflect.Value(*r).Interface())
}

// clientResponse represents the JSON-RPC 2.0 response structure
type clientResponse struct {
	Jsonrpc string     `json:"jsonrpc"`         // Always "2.0" for JSON-RPC 2.0
	Result  result     `json:"result"`          // The result value (custom unmarshaling)
	ID      int64      `json:"id"`              // Request ID for matching request/response
	Error   *respError `json:"error,omitempty"` // Error object if call failed
}

// ClientCloser is used to close Client from further use
type ClientCloser func()

// NewClient creates new josnrpc 2.0 client
//
// handler must be pointer to a struct with function fields
// Returned value closes the client connection
// TODO: Example
func NewClient(addr string, namespace string, handler interface{}) ClientCloser {
	// Get the type information of the handler parameter
	htyp := reflect.TypeOf(handler)
	// Ensure handler is a pointer (must be modifiable)
	if htyp.Kind() != reflect.Ptr {
		panic("expected handler to be a pointer")
	}
	// Get the underlying type that the pointer points to
	typ := htyp.Elem()
	// Ensure the underlying type is a struct
	if typ.Kind() != reflect.Struct {
		panic("handler should be a struct")
	}

	// Get the actual value of the handler for modification
	val := reflect.ValueOf(handler)

	// Counter for generating unique request IDs (thread-safe)
	var idCtr int64

	// Iterate through each field in the struct
	for i := 0; i < typ.NumField(); i++ {
		// Get field information
		f := typ.Field(i)
		// Get the type of this field
		ftyp := f.Type
		// Ensure each field is a function type
		if ftyp.Kind() != reflect.Func {
			panic("handler field not a func")
		}

		// Analyze the function signature to understand return values
		valOut, errOut, nout := processFuncOut(ftyp)

		// processResponse creates return values from successful RPC response
		processResponse := func(resp clientResponse, code int) []reflect.Value {
			// Create slice to hold all return values
			out := make([]reflect.Value, nout)

			// If function returns a value (not just error), extract it from response
			if valOut != -1 {
				out[valOut] = reflect.Value(resp.Result).Elem()
			}
			// If function returns an error, handle error from response
			if errOut != -1 {
				out[errOut] = reflect.New(errorType).Elem() // Create new error value
				if resp.Error != nil {
					// Set the error if response contains an error
					out[errOut].Set(reflect.ValueOf(resp.Error))
				}
			}

			return out
		}

		processError := func(err error) []reflect.Value {
			out := make([]reflect.Value, nout)

			if valOut != -1 {
				out[valOut] = reflect.New(ftyp.Out(valOut)).Elem()
			}
			if errOut != -1 {
				out[errOut] = reflect.New(errorType).Elem()
				out[errOut].Set(reflect.ValueOf(&ErrClient{err}))
			}

			return out
		}

		// Check if first parameter is context.Context
		hasCtx := 0
		if ftyp.NumIn() > 0 && ftyp.In(0) == contextType {
			hasCtx = 1 // Mark that this function expects context as first param
		}

		// Create a new function that will replace the field in the struct
		// This function will make the actual RPC call when invoked
		fn := reflect.MakeFunc(ftyp, func(args []reflect.Value) (results []reflect.Value) {
			// Generate unique ID for this request (thread-safe increment)
			id := atomic.AddInt64(&idCtr, 1)
			// Create parameters array (excluding context if present)
			params := make([]param, len(args)-hasCtx)
			// Convert arguments to param objects (skip context if present)
			for i, arg := range args[hasCtx:] {
				params[i] = param{
					v: arg, // Store the reflect.Value for JSON marshaling
				}
			}

			// Build JSON-RPC 2.0 request
			req := request{
				Jsonrpc: "2.0",                    // JSON-RPC version
				ID:      &id,                      // Request ID
				Method:  namespace + "." + f.Name, // Method name (namespace.fieldName)
				Params:  params,                   // Parameters
			}

			// Marshal request to JSON
			b, err := json.Marshal(&req)
			if err != nil {
				return processError(err) // Return error through function signature
			}

			// prepare / execute http request

			// Create HTTP POST request
			hreq, err := http.NewRequest("POST", addr, bytes.NewReader(b))
			if err != nil {
				return processError(err)
			}
			// If function has context parameter, attach it to HTTP request
			if hasCtx == 1 {
				hreq = hreq.WithContext(args[0].Interface().(context.Context))
			}
			// Set content type for JSON
			hreq.Header.Set("Content-Type", "application/json")

			// Execute the HTTP request
			httpResp, err := http.DefaultClient.Do(hreq)
			if err != nil {
				return processError(err)
			}

			// process response

			// Prepare response object
			var resp clientResponse
			// If function expects a return value, prepare result field for unmarshaling
			if valOut != -1 {
				resp.Result = result(reflect.New(ftyp.Out(valOut)))
			}

			// Decode JSON response
			if err := json.NewDecoder(httpResp.Body).Decode(&resp); err != nil {
				return processError(err)
			}

			// Close response body
			if err := httpResp.Body.Close(); err != nil {
				return processError(err)
			}

			// Verify request/response ID match (JSON-RPC requirement)
			if resp.ID != *req.ID {
				return processError(errors.New("request and response id didn't match"))
			}

			// Convert response to function return values
			return processResponse(resp, httpResp.StatusCode)
		})

		// Replace the struct field with our generated function
		// This makes the field callable and it will execute the RPC call
		val.Elem().Field(i).Set(fn)
	}

	// TODO: if this is still unused as of 2020, remove the closer stuff
	return func() {} // noop for now, not for long though
}
