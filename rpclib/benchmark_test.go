package rpclib

import (
	"context"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// Benchmark tests for RPC performance

func BenchmarkRPCServer_Add(b *testing.B) {
	server := NewServer()
	server.Register("test", &TestService{})

	reqJSON := `{
		"jsonrpc": "2.0",
		"method": "test.Add",
		"params": [5, 3],
		"id": 1
	}`

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest("POST", "/", strings.NewReader(reqJSON))
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
	}
}

func BenchmarkRPCServer_StructParam(b *testing.B) {
	server := NewServer()
	server.Register("test", &TestService{})

	reqJSON := `{
		"jsonrpc": "2.0",
		"method": "test.Divide",
		"params": [{"dividend": 10, "divisor": 3}],
		"id": 1
	}`

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest("POST", "/", strings.NewReader(reqJSON))
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
	}
}

func BenchmarkRPCClient_Add(b *testing.B) {
	server := NewServer()
	server.Register("test", &TestService{})
	testServer := httptest.NewServer(server)
	defer testServer.Close()

	var handlers TestClientHandlers
	closer := NewClient(testServer.URL, "test", &handlers)
	defer closer()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		handlers.Add(5, 3)
	}
}

func BenchmarkRPCClient_WithContext(b *testing.B) {
	server := NewServer()
	server.Register("test", &TestService{})
	testServer := httptest.NewServer(server)
	defer testServer.Close()

	var handlers TestClientHandlers
	closer := NewClient(testServer.URL, "test", &handlers)
	defer closer()

	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		handlers.Multiply(ctx, 6, 7)
	}
}

func BenchmarkProcessFuncOut(b *testing.B) {
	funcType := reflect.TypeOf(func(int, int) (int, error) { return 0, nil })

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		processFuncOut(funcType)
	}
}
