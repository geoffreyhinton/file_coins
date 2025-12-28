// Package rpclib provides JSON-RPC 2.0 client and server implementations
package rpclib

import (
	"bytes"         // For creating byte readers from parameter data
	"encoding/json" // For JSON marshaling/unmarshaling of requests/responses
	"fmt"           // For string formatting and error messages
	"net/http"      // For HTTP server functionality
	"reflect"       // For runtime reflection to dynamically call methods
)

// Standard JSON-RPC 2.0 error codes
const (
	rpcParseError     = -32700 // Invalid JSON was received by the server
	rpcMethodNotFound = -32601 // The method does not exist / is not available
	rpcInvalidParams  = -32602 // Invalid method parameter(s)
)

// rpcHandler stores all information needed to call a registered method dynamically
type rpcHandler struct {
	paramReceivers []reflect.Type // Types of each parameter for dynamic creation
	nParams        int            // Number of parameters (excluding receiver and context)

	receiver    reflect.Value // The object instance that owns the method
	handlerFunc reflect.Value // The actual method to be called

	hasCtx int // 1 if method expects context.Context as first param, 0 otherwise

	errOut int // Index of error return value (-1 if none)
	valOut int // Index of result return value (-1 if none)
}

// RPCServer provides a jsonrpc 2.0 http server handler
type RPCServer struct {
	methods map[string]rpcHandler // Maps method names to their handlers
}

// NewServer creates new RPC server
func NewServer() *RPCServer {
	return &RPCServer{
		methods: map[string]rpcHandler{}, // Initialize empty method registry
	}
}

// param represents a single parameter in a JSON-RPC request
type param struct {
	data []byte // Raw JSON data from the request (for server-side unmarshaling)

	v reflect.Value // Reflected value (for client-side marshaling)
}

// UnmarshalJSON implements json.Unmarshaler for param
// Stores raw JSON data without parsing it yet (lazy unmarshaling)
func (p *param) UnmarshalJSON(raw []byte) error {
	p.data = make([]byte, len(raw)) // Allocate new buffer
	copy(p.data, raw)               // Copy raw JSON data
	return nil
}

// MarshalJSON implements json.Marshaler for param
// Used by client to convert reflected values back to JSON
func (p *param) MarshalJSON() ([]byte, error) {
	return json.Marshal(p.v.Interface()) // Extract interface{} and marshal
}

// request represents a JSON-RPC 2.0 request structure
type request struct {
	Jsonrpc string  `json:"jsonrpc"`      // Must be "2.0" for JSON-RPC 2.0
	ID      *int64  `json:"id,omitempty"` // Request ID (null for notifications)
	Method  string  `json:"method"`       // Method name to call
	Params  []param `json:"params"`       // Array of parameters
}

// respError represents a JSON-RPC 2.0 error object
type respError struct {
	Code    int    `json:"code"`    // Error code (negative for JSON-RPC standard errors)
	Message string `json:"message"` // Human-readable error message
}

// Error implements the error interface for respError
func (e *respError) Error() string {
	// Check if it's a standard JSON-RPC error code
	if e.Code >= -32768 && e.Code <= -32000 {
		return fmt.Sprintf("RPC error (%d): %s", e.Code, e.Message)
	}
	return e.Message // Return just the message for custom error codes
}

// response represents a JSON-RPC 2.0 response structure
type response struct {
	Jsonrpc string      `json:"jsonrpc"`          // Always "2.0" for JSON-RPC 2.0
	Result  interface{} `json:"result,omitempty"` // Method result (omitted on error)
	ID      int64       `json:"id"`               // Matches the request ID
	Error   *respError  `json:"error,omitempty"`  // Error object (omitted on success)
}

// ServeHTTP implements http.Handler interface - handles incoming JSON-RPC requests
func (s *RPCServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Parse incoming JSON-RPC request
	var req request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		// Return parse error if JSON is invalid
		s.rpcError(w, &req, rpcParseError, err)
		return
	}
	// Look up the requested method in our registry
	handler, ok := s.methods[req.Method]
	if !ok {
		// Return method not found error
		s.rpcError(w, &req, rpcMethodNotFound, fmt.Errorf("method '%s' not found", req.Method))
		return
	}
	// Validate parameter count matches method signature
	if len(req.Params) != handler.nParams {
		s.rpcError(w, &req, rpcInvalidParams, fmt.Errorf("wrong param count"))
		return
	}
	// Prepare arguments array for method call
	// [receiver, context?, param1, param2, ...]
	callParams := make([]reflect.Value, 1+handler.hasCtx+handler.nParams)
	callParams[0] = handler.receiver // First argument is always the receiver
	// Add context parameter if method expects it
	if handler.hasCtx == 1 {
		callParams[1] = reflect.ValueOf(r.Context()) // Pass HTTP request context
	}
	// Process each parameter: unmarshal JSON into correct Go type
	for i := 0; i < handler.nParams; i++ {
		// Create new instance of the expected parameter type
		rp := reflect.New(handler.paramReceivers[i])
		// Unmarshal JSON parameter data into the typed instance
		if err := json.NewDecoder(bytes.NewReader(req.Params[i].data)).Decode(rp.Interface()); err != nil {
			s.rpcError(w, &req, rpcParseError, err)
			return
		}

		// Add the parameter to call arguments (skip receiver and optional context)
		callParams[i+1+handler.hasCtx] = reflect.ValueOf(rp.Elem().Interface())
	}
	// Invoke the actual method with all prepared parameters
	callResult := handler.handlerFunc.Call(callParams)
	// Handle notifications (requests without ID) - no response needed
	if req.ID == nil {
		return // notification - don't send response
	}

	// Build JSON-RPC 2.0 response
	resp := response{
		Jsonrpc: "2.0",   // JSON-RPC version
		ID:      *req.ID, // Match request ID
	}
	// Handle error return value if method has one
	if handler.errOut != -1 {
		err := callResult[handler.errOut].Interface() // Extract error from results
		if err != nil {
			// Set error in response if method returned an error
			resp.Error = &respError{
				Code:    1,                   // Custom error code
				Message: err.(error).Error(), // Error message
			}
		}
	}
	// Handle result return value if method has one
	if handler.valOut != -1 {
		resp.Result = callResult[handler.valOut].Interface() // Extract result
	}
	// Send JSON response back to client
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		fmt.Println(err) // Log encoding errors
		return
	}
}

// rpcError sends a JSON-RPC 2.0 error response
func (s *RPCServer) rpcError(w http.ResponseWriter, req *request, code int, err error) {
	w.WriteHeader(500) // Set HTTP status to 500 for RPC errors
	if req.ID == nil { // Don't send response for notifications
		return
	}

	// Build error response
	resp := response{
		Jsonrpc: "2.0",   // JSON-RPC version
		ID:      *req.ID, // Match request ID
		Error: &respError{ // Error object
			Code:    code,        // JSON-RPC error code
			Message: err.Error(), // Error message
		},
	}

	// Send error response (ignore encoding errors)
	_ = json.NewEncoder(w).Encode(resp)
}

// Register registers new RPC handler
//
// Handler is any value with methods defined
func (s *RPCServer) Register(namespace string, r interface{}) {
	// Get reflection information about the handler
	val := reflect.ValueOf(r)
	// Iterate through all public methods of the handler
	for i := 0; i < val.NumMethod(); i++ {
		// Get method information
		method := val.Type().Method(i)
		// Get the function type to analyze signature
		funcType := method.Func.Type()
		// Check if method expects context as first parameter
		hasCtx := 0
		if funcType.NumIn() >= 2 && funcType.In(1) == contextType {
			hasCtx = 1 // Mark that context is expected
		}

		// Calculate number of actual parameters (excluding receiver and context)
		ins := funcType.NumIn() - 1 - hasCtx
		// Store parameter types for later dynamic creation
		recvs := make([]reflect.Type, ins)
		for i := 0; i < ins; i++ {
			// Get type of each parameter (skip receiver and optional context)
			recvs[i] = method.Type.In(i + 1 + hasCtx)
		}
		// Analyze return values to understand method signature
		valOut, errOut, _ := processFuncOut(funcType)
		// Register this method in the server's method registry
		s.methods[namespace+"."+method.Name] = rpcHandler{
			paramReceivers: recvs, // Parameter types
			nParams:        ins,   // Parameter count

			handlerFunc: method.Func, // The actual method to call
			receiver:    val,         // The object instance

			hasCtx: hasCtx, // Whether context is expected

			errOut: errOut, // Error return index
			valOut: valOut, // Value return index
		}
	}
}

// processFuncOut analyzes a method's return signature
// Returns: (valueReturnIndex, errorReturnIndex, totalReturns)
func processFuncOut(funcType reflect.Type) (valOut int, errOut int, n int) {
	// Initialize indices as "not found"
	errOut = -1
	valOut = -1
	// Get total number of return values
	n = funcType.NumOut()

	// Analyze return signature based on count
	switch n {
	case 0:
		// Method returns nothing (e.g., notifications)
	case 1:
		// Method returns either a value OR an error
		if funcType.Out(0) == errorType {
			errOut = 0 // Single error return
		} else {
			valOut = 0 // Single value return
		}
	case 2:
		// Method returns (value, error) - standard Go pattern
		valOut = 0
		errOut = 1
		// Validate that second return is actually an error
		if funcType.Out(1) != errorType {
			panic("expected error as second return value")
		}
	default:
		// More than 2 returns not supported
		panic("too many error values")
	}

	return
}

// Compile-time check that respError implements error interface
var _ error = &respError{}
