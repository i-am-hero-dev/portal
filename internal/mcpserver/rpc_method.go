// Package mcpserver — rpc_method.go names the MCP method for the access log.
package mcpserver

import (
	"bytes"
	"encoding/json"
	"regexp"
)

// rpcMethodName is what a method name looks like ("tools/list",
// "notifications/initialized"). The client writes it, so anything else is
// not copied into the log.
var rpcMethodName = regexp.MustCompile(`^[A-Za-z][A-Za-z_/]{0,63}$`)

// rpcMethod reads the method of a JSON-RPC message: "batch" for an array,
// "other" for a message without a usable method.
func rpcMethod(body []byte) string {
	if b := bytes.TrimLeft(body, " \t\r\n"); len(b) > 0 && b[0] == '[' {
		return "batch"
	}
	var msg struct {
		Method string `json:"method"`
	}
	if json.Unmarshal(body, &msg) != nil || !rpcMethodName.MatchString(msg.Method) {
		return "other"
	}
	return msg.Method
}
