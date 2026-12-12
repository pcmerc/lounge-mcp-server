// Package mcp defines the wire types. Messages are JSON-RPC 2.0 shaped, which
// keeps the article's simple {"id","method","params"} requests working while
// also being compatible with standard MCP clients.
package mcp

import (
	"encoding/json"
	"fmt"
)

const JSONRPCVersion = "2.0"

// Standard JSON-RPC error codes plus a few server-defined ones.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternal       = -32603

	CodeToolFailed  = -32000
	CodeModelFailed = -32001
	CodeNotFound    = -32002
)

// Request is an incoming call. ID may be a string or number; a missing or null
// ID marks a notification, which gets no response.
type Request struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func (r Request) IsNotification() bool {
	return len(r.ID) == 0 || string(r.ID) == "null"
}

// Bind decodes params into v. Empty params leave v untouched.
func (r Request) Bind(v any) error {
	if len(r.Params) == 0 || string(r.Params) == "null" {
		return nil
	}
	return json.Unmarshal(r.Params, v)
}

type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *Error) Error() string { return e.Message }

func NewError(code int, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

func (e *Error) WithData(d any) *Error {
	e.Data = d
	return e
}
