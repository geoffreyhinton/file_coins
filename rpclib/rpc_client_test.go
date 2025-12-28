package rpclib

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Test client handlers struct
type TestClientHandlers struct {
	Add      func(a, b int) (int, error)
	Multiply func(ctx context.Context, a, b int) (int, error)
	Divide   func(req DivisionRequest) (DivisionResult, error)
	Reset    func() error
	Log      func(message string)
}

func TestNewClient_ValidStruct(t *testing.T) {
	// Create test server
	server := NewServer()
	server.Register("test", &TestService{})
	testServer := httptest.NewServer(server)
	defer testServer.Close()

	// Create client handlers
	var handlers TestClientHandlers
	closer := NewClient(testServer.URL, "test", &handlers)
	defer closer()

	// Verify handlers are not nil (functions were created)
	val := reflect.ValueOf(handlers)
	typ := reflect.TypeOf(handlers)

	for i := 0; i < typ.NumField(); i++ {
		field := val.Field(i)
		if field.IsNil() {
			t.Errorf("Handler field %s is nil", typ.Field(i).Name)
		}
	}
}

func TestNewClient_PanicCases(t *testing.T) {
	tests := []struct {
		name        string
		handler     interface{}
		expectPanic string
	}{
		{
			name:        "not a pointer",
			handler:     TestClientHandlers{},
			expectPanic: "expected handler to be a pointer",
		},
		{
			name:        "not a struct",
			handler:     new(int),
			expectPanic: "handler should be a struct",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r == nil {
					t.Error("Expected panic")
				} else if !strings.Contains(r.(string), tt.expectPanic) {
					t.Errorf("Expected panic containing '%s', got '%v'", tt.expectPanic, r)
				}
			}()

			NewClient("http://localhost", "test", tt.handler)
		})
	}
}

func TestRPCClient_Add(t *testing.T) {
	// Setup test server
	server := NewServer()
	server.Register("test", &TestService{})
	testServer := httptest.NewServer(server)
	defer testServer.Close()

	// Setup client
	var handlers TestClientHandlers
	closer := NewClient(testServer.URL, "test", &handlers)
	defer closer()

	// Test Add method
	result, err := handlers.Add(5, 3)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	if result != 8 {
		t.Errorf("Expected result 8, got %d", result)
	}
}

func TestRPCClient_MultiplyWithContext(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})
	testServer := httptest.NewServer(server)
	defer testServer.Close()

	var handlers TestClientHandlers
	closer := NewClient(testServer.URL, "test", &handlers)
	defer closer()

	// Test with context
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	result, err := handlers.Multiply(ctx, 7, 6)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	if result != 42 {
		t.Errorf("Expected result 42, got %d", result)
	}
}

func TestRPCClient_StructParameters(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})
	testServer := httptest.NewServer(server)
	defer testServer.Close()

	var handlers TestClientHandlers
	closer := NewClient(testServer.URL, "test", &handlers)
	defer closer()

	// Test with struct parameter
	req := DivisionRequest{Dividend: 10, Divisor: 3}
	result, err := handlers.Divide(req)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	expectedQuotient := 10.0 / 3.0
	if result.Quotient != expectedQuotient {
		t.Errorf("Expected quotient %f, got %f", expectedQuotient, result.Quotient)
	}
	if result.Remainder != 1 {
		t.Errorf("Expected remainder 1, got %d", result.Remainder)
	}
}

func TestRPCClient_ErrorResponse(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})
	testServer := httptest.NewServer(server)
	defer testServer.Close()

	var handlers TestClientHandlers
	closer := NewClient(testServer.URL, "test", &handlers)
	defer closer()

	// Test division by zero (should return error)
	req := DivisionRequest{Dividend: 10, Divisor: 0}
	_, err := handlers.Divide(req)

	if err == nil {
		t.Error("Expected error for division by zero")
	}

	// Check if it's a respError
	respErr, ok := err.(*respError)
	if !ok {
		t.Errorf("Expected *respError, got %T", err)
	} else {
		if !strings.Contains(respErr.Message, "division by zero") {
			t.Errorf("Expected division by zero error, got: %s", respErr.Message)
		}
	}
}

func TestRPCClient_OnlyErrorReturn(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})
	testServer := httptest.NewServer(server)
	defer testServer.Close()

	var handlers TestClientHandlers
	closer := NewClient(testServer.URL, "test", &handlers)
	defer closer()

	// Test method with only error return
	err := handlers.Reset()
	if err != nil {
		t.Errorf("Unexpected error: %v", err)
	}
}

func TestRPCClient_Notification(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})
	testServer := httptest.NewServer(server)
	defer testServer.Close()

	var handlers TestClientHandlers
	closer := NewClient(testServer.URL, "test", &handlers)
	defer closer()

	// Test notification (no return values)
	// This should not panic or error
	handlers.Log("test message")
}

func TestRPCClient_NetworkError(t *testing.T) {
	// Use invalid URL to trigger network error
	var handlers TestClientHandlers
	closer := NewClient("http://invalid-url-that-does-not-exist", "test", &handlers)
	defer closer()

	// This should return an ErrClient
	_, err := handlers.Add(5, 3)

	if err == nil {
		t.Error("Expected network error")
	}

	errClient, ok := err.(*ErrClient)
	if !ok {
		t.Errorf("Expected *ErrClient, got %T", err)
	} else {
		if errClient.err == nil {
			t.Error("Expected wrapped error in ErrClient")
		}
	}
}

func TestRPCClient_ServerError(t *testing.T) {
	// Create server that returns HTTP errors
	errorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		w.Write([]byte("Internal Server Error"))
	}))
	defer errorServer.Close()

	var handlers TestClientHandlers
	closer := NewClient(errorServer.URL, "test", &handlers)
	defer closer()

	// This should handle the server error
	_, err := handlers.Add(5, 3)

	// Should get an error (though the exact type depends on JSON parsing)
	if err == nil {
		t.Error("Expected error from server")
	}
}

func TestRPCClient_InvalidResponse(t *testing.T) {
	// Create server that returns invalid JSON
	invalidServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{invalid json}`))
	}))
	defer invalidServer.Close()

	var handlers TestClientHandlers
	closer := NewClient(invalidServer.URL, "test", &handlers)
	defer closer()

	_, err := handlers.Add(5, 3)

	if err == nil {
		t.Error("Expected JSON parsing error")
	}

	errClient, ok := err.(*ErrClient)
	if !ok {
		t.Errorf("Expected *ErrClient, got %T", err)
	} else {
		if errClient.err == nil {
			t.Error("Expected wrapped error in ErrClient")
		}
	}
}

func TestErrClient_Error(t *testing.T) {
	originalErr := &respError{Code: -1, Message: "test error"}
	errClient := &ErrClient{err: originalErr}

	expected := "RPC client error: test error"
	if errClient.Error() != expected {
		t.Errorf("Expected '%s', got '%s'", expected, errClient.Error())
	}
}

func TestErrClient_Unwrap(t *testing.T) {
	originalErr := &respError{Code: -1, Message: "test error"}
	errClient := &ErrClient{err: originalErr}

	// Note: The current Unwrap method signature is incorrect
	// It should be: func (e *ErrClient) Unwrap() error { return e.err }
	// But testing the current implementation
	unwrapped := errClient.Unwrap(originalErr)
	if unwrapped != originalErr {
		t.Errorf("Expected unwrapped error to be original error")
	}
}

func TestResult_UnmarshalJSON(t *testing.T) {
	// Test unmarshaling into a result
	var intVal int = 42
	r := result(reflect.ValueOf(&intVal))

	jsonData := []byte(`123`)
	err := r.UnmarshalJSON(jsonData)
	if err != nil {
		t.Fatalf("UnmarshalJSON failed: %v", err)
	}

	if intVal != 123 {
		t.Errorf("Expected 123, got %d", intVal)
	}
}

func TestParam_MarshalJSON(t *testing.T) {
	// Test marshaling a param
	val := reflect.ValueOf(42)
	p := param{v: val}

	jsonData, err := p.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON failed: %v", err)
	}

	expected := "42"
	if string(jsonData) != expected {
		t.Errorf("Expected %s, got %s", expected, string(jsonData))
	}
}

func TestParam_UnmarshalJSON(t *testing.T) {
	var p param
	rawData := []byte(`{"test": "value"}`)

	err := p.UnmarshalJSON(rawData)
	if err != nil {
		t.Fatalf("UnmarshalJSON failed: %v", err)
	}

	if string(p.data) != string(rawData) {
		t.Errorf("Expected %s, got %s", string(rawData), string(p.data))
	}
}

func TestClientResponse_IDMismatch(t *testing.T) {
	// Create server that returns wrong ID
	wrongIDServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Parse request to get ID
		var req request
		json.NewDecoder(r.Body).Decode(&req)

		// Return response with different ID
		resp := response{
			Jsonrpc: "2.0",
			Result:  42,
			ID:      *req.ID + 1, // Wrong ID
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer wrongIDServer.Close()

	var handlers TestClientHandlers
	closer := NewClient(wrongIDServer.URL, "test", &handlers)
	defer closer()

	_, err := handlers.Add(5, 3)

	if err == nil {
		t.Error("Expected ID mismatch error")
	}

	errClient, ok := err.(*ErrClient)
	if !ok {
		t.Errorf("Expected *ErrClient, got %T", err)
	} else {
		if !strings.Contains(errClient.Error(), "didn't match") {
			t.Errorf("Expected ID mismatch error, got: %s", errClient.Error())
		}
	}
}
