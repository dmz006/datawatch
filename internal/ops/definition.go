// Package ops describes each action once, for every surface. It imports no surface package so that all of them can use it.
package ops

import (
	"encoding/json"
	"reflect"
)

// Definition is an operation without its handler, so that processes with no daemon state can read it.
type Definition struct {
	ID          string
	Summary     string
	Description string
	Examples    []Example
	Tags        Tags
	HowTo       string
	// Input is a struct. Its field tags are json, desc, required ("true") and cli (the flag name).
	Input      reflect.Type
	Output     reflect.Type
	Names      Names
	Record     Record
	Events     []string
	Permission string
	// Level is text because the list of level words belongs to the settings table.
	Level    string
	Mode     Mode
	Surfaces Surfaces
}

type Example struct {
	Name   string
	Input  json.RawMessage
	Output json.RawMessage
}

type Tags struct {
	Area string
	Role string
}

// Names are written out and never derived, so that a move keeps today's names.
type Names struct {
	REST RESTName
	MCP  string
	CLI  CLIName
	Chat ChatName
}

type RESTName struct {
	Method string
	Path   string
}

type CLIName struct {
	Words []string
	Reply Reply
}

type ChatName struct {
	Verb string
	// RestField is the input field that the rest of the line fills; key=value pairs fill the others.
	RestField string
	Reply     Reply
}

type Reply struct {
	Form  ReplyForm
	Title string
}

type ReplyForm string

const (
	ReplyJSON      ReplyForm = "json"
	ReplyTitleBody ReplyForm = "title_body"
)

// Record is what a call writes. A read leaves both empty.
type Record struct {
	Kind        string
	AuditAction string
}

type Mode string

const (
	Immediate   Mode = "immediate"
	LongRunning Mode = "long_running"
)

// Surfaces says where an operation is offered; whois.Surface says how one call came in.
type Surfaces struct {
	REST    Offer
	MCP     Offer
	CLI     Offer
	Chat    Offer
	OpenAPI Offer
	WebApp  WebApp
}

type Offer struct {
	Offered bool
	Reason  string
}

type WebApp struct {
	Screen string
	Reason string
}
