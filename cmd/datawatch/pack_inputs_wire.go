package main

import (
	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/server"
)

func wirePackInputs(amgr *autonomouspkg.Manager, srv *server.HTTPServer) {
	if srv != nil {
		amgr.SetPackInputsReader(srv.PackInputValues)
	}
}
