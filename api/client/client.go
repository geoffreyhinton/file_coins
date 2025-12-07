package client

import (
	"github.com/geoffreyhinton/file_coins/api"
	"github.com/geoffreyhinton/file_coins/rpclib"
)

func NewRPC(addr string) api.API {
	var res api.Struct
	rpclib.NewClient(addr, "Filecoin", &res.Internal)
	return &res
}
