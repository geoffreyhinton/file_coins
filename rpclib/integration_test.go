package rpclib

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// Integration tests that test client and server together
func TestIntegration_FullRoundTrip(t *testing.T) {
	// Setup server
	server := NewServer()
	server.Register("math", &TestService{})
	testServer := httptest.NewServer(server)
	defer testServer.Close()

	// Setup client
	var handlers TestClientHandlers
	closer := NewClient(testServer.URL, "math", &handlers)
	defer closer()

	t.Run("Add", func(t *testing.T) {
		result, err := handlers.Add(10, 20)
		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}
		if result != 30 {
			t.Errorf("Expected 30, got %d", result)
		}
	})

	t.Run("Multiply with context", func(t *testing.T) {
		ctx := context.Background()
		result, err := handlers.Multiply(ctx, 6, 7)
		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}
		if result != 42 {
			t.Errorf("Expected 42, got %d", result)
		}
	})

	t.Run("Struct parameters", func(t *testing.T) {
		req := DivisionRequest{Dividend: 15, Divisor: 4}
		result, err := handlers.Divide(req)
		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}

		expectedQuotient := 15.0 / 4.0
		if result.Quotient != expectedQuotient {
			t.Errorf("Expected quotient %f, got %f", expectedQuotient, result.Quotient)
		}
		if result.Remainder != 3 {
			t.Errorf("Expected remainder 3, got %d", result.Remainder)
		}
	})

	t.Run("Error handling", func(t *testing.T) {
		req := DivisionRequest{Dividend: 10, Divisor: 0}
		_, err := handlers.Divide(req)

		if err == nil {
			t.Error("Expected error for division by zero")
		}

		if !strings.Contains(err.Error(), "division by zero") {
			t.Errorf("Expected division by zero error, got: %s", err.Error())
		}
	})

	t.Run("Method with only error return", func(t *testing.T) {
		err := handlers.Reset()
		if err != nil {
			t.Errorf("Unexpected error: %v", err)
		}
	})

	t.Run("Notification (no response)", func(t *testing.T) {
		// This should complete without error
		handlers.Log("Integration test message")
	})
}

func TestIntegration_MultipleNamespaces(t *testing.T) {
	// Setup server with multiple services
	server := NewServer()
	server.Register("math", &TestService{})
	server.Register("calc", &TestService{}) // Same service, different namespace
	testServer := httptest.NewServer(server)
	defer testServer.Close()

	// Setup clients for different namespaces
	var mathHandlers TestClientHandlers
	var calcHandlers TestClientHandlers

	mathCloser := NewClient(testServer.URL, "math", &mathHandlers)
	defer mathCloser()

	calcCloser := NewClient(testServer.URL, "calc", &calcHandlers)
	defer calcCloser()

	// Test both namespaces work independently
	mathResult, err := mathHandlers.Add(5, 5)
	if err != nil {
		t.Fatalf("Math namespace error: %v", err)
	}
	if mathResult != 10 {
		t.Errorf("Expected 10, got %d", mathResult)
	}

	calcResult, err := calcHandlers.Add(3, 7)
	if err != nil {
		t.Fatalf("Calc namespace error: %v", err)
	}
	if calcResult != 10 {
		t.Errorf("Expected 10, got %d", calcResult)
	}
}

func TestIntegration_ConcurrentRequests(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})
	testServer := httptest.NewServer(server)
	defer testServer.Close()

	var handlers TestClientHandlers
	closer := NewClient(testServer.URL, "test", &handlers)
	defer closer()

	// Test concurrent requests
	const numRequests = 10
	results := make(chan int, numRequests)
	errors := make(chan error, numRequests)

	for i := 0; i < numRequests; i++ {
		go func(a, b int) {
			result, err := handlers.Add(a, b)
			if err != nil {
				errors <- err
			} else {
				results <- result
			}
		}(i, i+1)
	}

	// Collect results
	for i := 0; i < numRequests; i++ {
		select {
		case result := <-results:
			// Each result should be 2*i + 1 for i-th request
			// But we can't predict which result belongs to which goroutine
			// So just verify we get reasonable results
			if result < 1 || result > 20 {
				t.Errorf("Unexpected result: %d", result)
			}
		case err := <-errors:
			t.Errorf("Unexpected error: %v", err)
		}
	}
}

func TestIntegration_JSONRPCCompliance(t *testing.T) {
	server := NewServer()
	server.Register("test", &TestService{})
	testServer := httptest.NewServer(server)
	defer testServer.Close()

	tests := []struct {
		name     string
		request  string
		wantCode int
		wantErr  *int // nil if no error expected, otherwise error code
	}{
		{
			name: "Valid request",
			request: `{
				"jsonrpc": "2.0",
				"method": "test.Add",
				"params": [1, 2],
				"id": 1
			}`,
			wantCode: 200,
		},
		{
			name:     "Invalid JSON",
			request:  `{invalid}`,
			wantCode: 500,
			wantErr:  &[]int{rpcParseError}[0],
		},
		{
			name: "Method not found",
			request: `{
				"jsonrpc": "2.0",
				"method": "test.NonExistent",
				"params": [],
				"id": 1
			}`,
			wantCode: 500,
			wantErr:  &[]int{rpcMethodNotFound}[0],
		},
		{
			name: "Invalid params",
			request: `{
				"jsonrpc": "2.0",
				"method": "test.Add",
				"params": [1],
				"id": 1
			}`,
			wantCode: 500,
			wantErr:  &[]int{rpcInvalidParams}[0],
		},
		{
			name: "Notification",
			request: `{
				"jsonrpc": "2.0",
				"method": "test.Log",
				"params": ["test"]
			}`,
			wantCode: 200,
			// No response body expected for notifications
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/", strings.NewReader(tt.request))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()

			server.ServeHTTP(w, req)

			if w.Code != tt.wantCode {
				t.Errorf("Expected status %d, got %d", tt.wantCode, w.Code)
			}

			if tt.name == "Notification" {
				// Notifications should have empty response
				if w.Body.Len() > 0 {
					t.Errorf("Expected empty response for notification, got: %s", w.Body.String())
				}
				return
			}

			if w.Body.Len() > 0 {
				var resp response
				if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
					t.Fatalf("Failed to decode response: %v", err)
				}

				if resp.Jsonrpc != "2.0" {
					t.Errorf("Expected jsonrpc '2.0', got '%s'", resp.Jsonrpc)
				}

				if tt.wantErr != nil {
					if resp.Error == nil {
						t.Error("Expected error in response")
					} else if resp.Error.Code != *tt.wantErr {
						t.Errorf("Expected error code %d, got %d", *tt.wantErr, resp.Error.Code)
					}
				} else {
					if resp.Error != nil {
						t.Errorf("Unexpected error: %v", resp.Error)
					}
				}
			}
		})
	}
}
