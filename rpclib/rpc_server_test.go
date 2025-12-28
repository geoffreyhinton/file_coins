package rpclib

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// Test service for unit tests
type TestService struct{}

// Simple method with two parameters
func (t *TestService) Add(a, b int) (int, error) {
	return a + b, nil
}

// Method with context parameter
func (t *TestService) Multiply(ctx context.Context, a, b int) (int, error) {
	return a * b, nil
}

// Method with struct parameter
type DivisionRequest struct {
	Dividend int `json:"dividend"`
	Divisor  int `json:"divisor"`
}

type DivisionResult struct {
	Quotient  float64 `json:"quotient"`
	Remainder int     `json:"remainder"`
}

func (t *TestService) Divide(req DivisionRequest) (DivisionResult, error) {
	if req.Divisor == 0 {
		return DivisionResult{}, &respError{Code: -1, Message: "division by zero"}
	}
	return DivisionResult{
		Quotient:  float64(req.Dividend) / float64(req.Divisor),
		Remainder: req.Dividend % req.Divisor,
	}, nil
}

// Method with only error return
func (t *TestService) Reset() error {
	return nil
}

// Method with no return values (notification)
func (t *TestService) Log(message string) {
	// Just a notification method
}

// Method that returns an error
func (t *TestService) ErrorMethod() error {
	return &respError{Code: -2, Message: "test error"}
}

func TestRPCServer_Register(t *testing.T) {
	server := NewServer()
	service := &TestService{}

	// Test registration
	server.Register("test", service)

	// Verify methods were registered
	expectedMethods := []string{
		"test.Add",
		"test.Multiply",
		"test.Divide",
		"test.Reset",
		"test.Log",
		"test.ErrorMethod",
	}

	for _, methodName := range expectedMethods {
		if _, exists := server.methods[methodName]; !exists {
			t.Errorf("Method %s was not registered", methodName)
		}
	}
}

func TestRPCServer_ServeHTTP_Add(t *testing.T) {
	// Setup server
	server := NewServer()
	server.Register("test", &TestService{})

	// Create test request
	reqJSON := `{
		"jsonrpc": "2.0",
		"method": "test.Add",
		"params": [5, 3],
		"id": 1
	}`

	req := httptest.NewRequest("POST", "/", strings.NewReader(reqJSON))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	// Execute request
	server.ServeHTTP(w, req)

	// Verify response
	if w.Code != 200 {
		t.Errorf("Expected status 200, got %d", w.Code)
	}

	var resp response
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("Failed to decode response: %v", err)
	}

	// Check response fields
	if resp.Jsonrpc != "2.0" {
		t.Errorf("Expected jsonrpc '2.0', got '%s'", resp.Jsonrpc)
	}
	if resp.ID != 1 {
		t.Errorf("Expected id 1, got %d", resp.ID)
	}
	if resp.Error != nil {
		t.Errorf("Unexpected error: %v", resp.Error)
	}

	// Check result
	result, ok := resp.Result.(float64) // JSON numbers are float64
	if !ok {
		t.Errorf("Expected result to be number, got %T", resp.Result)
	}
	if int(result) != 8 {
		t.Errorf("Expected result 8, got %v", result)
	}
}

func TestRPCServer_ServeHTTP_Multiply_WithContext(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})

	reqJSON := `{
		"jsonrpc": "2.0", 
		"method": "test.Multiply",
		"params": [7, 6],
		"id": 2
	}`

	req := httptest.NewRequest("POST", "/", strings.NewReader(reqJSON))
	w := httptest.NewRecorder()

	server.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Errorf("Expected status 200, got %d", w.Code)
	}

	var resp response
	json.NewDecoder(w.Body).Decode(&resp)

	result := int(resp.Result.(float64))
	if result != 42 {
		t.Errorf("Expected result 42, got %d", result)
	}
}

func TestRPCServer_ServeHTTP_StructParam(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})

	reqJSON := `{
		"jsonrpc": "2.0",
		"method": "test.Divide",
		"params": [{"dividend": 10, "divisor": 3}],
		"id": 3
	}`

	req := httptest.NewRequest("POST", "/", strings.NewReader(reqJSON))
	w := httptest.NewRecorder()

	server.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Errorf("Expected status 200, got %d", w.Code)
	}

	var resp response
	json.NewDecoder(w.Body).Decode(&resp)

	// Result should be a map when unmarshaled from JSON
	result, ok := resp.Result.(map[string]interface{})
	if !ok {
		t.Errorf("Expected result to be map, got %T", resp.Result)
	}

	quotient := result["quotient"].(float64)
	remainder := int(result["remainder"].(float64))

	expectedQuotient := 10.0 / 3.0
	if quotient != expectedQuotient {
		t.Errorf("Expected quotient %f, got %f", expectedQuotient, quotient)
	}
	if remainder != 1 {
		t.Errorf("Expected remainder 1, got %d", remainder)
	}
}

func TestRPCServer_ServeHTTP_Notification(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})

	// Request without ID (notification)
	reqJSON := `{
		"jsonrpc": "2.0",
		"method": "test.Log",
		"params": ["test message"]
	}`

	req := httptest.NewRequest("POST", "/", strings.NewReader(reqJSON))
	w := httptest.NewRecorder()

	server.ServeHTTP(w, req)

	// Notifications should not return a response
	if w.Body.Len() != 0 {
		t.Errorf("Expected empty response for notification, got: %s", w.Body.String())
	}
}

func TestRPCServer_ServeHTTP_MethodNotFound(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})

	reqJSON := `{
		"jsonrpc": "2.0",
		"method": "test.NonExistent",
		"params": [],
		"id": 1
	}`

	req := httptest.NewRequest("POST", "/", strings.NewReader(reqJSON))
	w := httptest.NewRecorder()

	server.ServeHTTP(w, req)

	if w.Code != 500 {
		t.Errorf("Expected status 500, got %d", w.Code)
	}

	var resp response
	json.NewDecoder(w.Body).Decode(&resp)

	if resp.Error == nil {
		t.Error("Expected error response")
	}
	if resp.Error.Code != rpcMethodNotFound {
		t.Errorf("Expected error code %d, got %d", rpcMethodNotFound, resp.Error.Code)
	}
}

func TestRPCServer_ServeHTTP_InvalidParams(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})

	// Wrong number of parameters
	reqJSON := `{
		"jsonrpc": "2.0",
		"method": "test.Add", 
		"params": [5],
		"id": 1
	}`

	req := httptest.NewRequest("POST", "/", strings.NewReader(reqJSON))
	w := httptest.NewRecorder()

	server.ServeHTTP(w, req)

	if w.Code != 500 {
		t.Errorf("Expected status 500, got %d", w.Code)
	}

	var resp response
	json.NewDecoder(w.Body).Decode(&resp)

	if resp.Error == nil {
		t.Error("Expected error response")
	}
	if resp.Error.Code != rpcInvalidParams {
		t.Errorf("Expected error code %d, got %d", rpcInvalidParams, resp.Error.Code)
	}
}

func TestRPCServer_ServeHTTP_ParseError(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})

	// Invalid JSON
	reqJSON := `{invalid json}`

	req := httptest.NewRequest("POST", "/", strings.NewReader(reqJSON))
	w := httptest.NewRecorder()

	server.ServeHTTP(w, req)

	if w.Code != 500 {
		t.Errorf("Expected status 500, got %d", w.Code)
	}
}

func TestRPCServer_ServeHTTP_MethodError(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})

	reqJSON := `{
		"jsonrpc": "2.0",
		"method": "test.ErrorMethod",
		"params": [],
		"id": 1
	}`

	req := httptest.NewRequest("POST", "/", strings.NewReader(reqJSON))
	w := httptest.NewRecorder()

	server.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Errorf("Expected status 200, got %d", w.Code)
	}

	var resp response
	json.NewDecoder(w.Body).Decode(&resp)

	if resp.Error == nil {
		t.Error("Expected error response")
	}
	if resp.Error.Code != 1 {
		t.Errorf("Expected error code 1, got %d", resp.Error.Code)
	}
	if resp.Error.Message != "test error" {
		t.Errorf("Expected error message 'test error', got '%s'", resp.Error.Message)
	}
}

func TestRPCServer_ServeHTTP_DivisionByZero(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})

	reqJSON := `{
		"jsonrpc": "2.0",
		"method": "test.Divide",
		"params": [{"dividend": 10, "divisor": 0}],
		"id": 1
	}`

	req := httptest.NewRequest("POST", "/", strings.NewReader(reqJSON))
	w := httptest.NewRecorder()

	server.ServeHTTP(w, req)

	var resp response
	json.NewDecoder(w.Body).Decode(&resp)

	if resp.Error == nil {
		t.Error("Expected error for division by zero")
	}
	if !strings.Contains(resp.Error.Message, "division by zero") {
		t.Errorf("Expected division by zero error, got: %s", resp.Error.Message)
	}
}

func TestProcessFuncOut(t *testing.T) {
	tests := []struct {
		name        string
		method      interface{}
		expectVal   int
		expectErr   int
		expectPanic bool
	}{
		{
			name:      "no returns",
			method:    func() {},
			expectVal: -1,
			expectErr: -1,
		},
		{
			name:      "error only",
			method:    func() error { return nil },
			expectVal: -1,
			expectErr: 0,
		},
		{
			name:      "value only",
			method:    func() int { return 0 },
			expectVal: 0,
			expectErr: -1,
		},
		{
			name:      "value and error",
			method:    func() (int, error) { return 0, nil },
			expectVal: 0,
			expectErr: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.expectPanic {
				defer func() {
					if r := recover(); r == nil {
						t.Error("Expected panic")
					}
				}()
			}

			funcType := reflect.TypeOf(tt.method)
			valOut, errOut, _ := processFuncOut(funcType)

			if valOut != tt.expectVal {
				t.Errorf("Expected valOut %d, got %d", tt.expectVal, valOut)
			}
			if errOut != tt.expectErr {
				t.Errorf("Expected errOut %d, got %d", tt.expectErr, errOut)
			}
		})
	}
}

func TestRespError_Error(t *testing.T) {
	tests := []struct {
		name     string
		code     int
		message  string
		expected string
	}{
		{
			name:     "standard error code",
			code:     -32700,
			message:  "Parse error",
			expected: "RPC error (-32700): Parse error",
		},
		{
			name:     "custom error code",
			code:     1,
			message:  "Custom error",
			expected: "Custom error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := &respError{
				Code:    tt.code,
				Message: tt.message,
			}

			if err.Error() != tt.expected {
				t.Errorf("Expected '%s', got '%s'", tt.expected, err.Error())
			}
		})
	}
}
