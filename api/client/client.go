package client

import "github.com/geoffreyhinton/file_coins/api"

// NewRPC creates a new http jsonrpc client.
func NewRPC(addr string) api.API {
	var res api.Struct
	rpclib.NewClient(addr, "Filecoin", &res.Internal)
	return &res
}
