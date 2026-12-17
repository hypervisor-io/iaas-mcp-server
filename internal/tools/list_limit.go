package tools

import (
	"reflect"
	"regexp"
)

// List paging for every list tool (MCP-PAGING-351).
//
// The client walks every page of a list endpoint. Without a bound, one call on a
// large table (tasks, logs) could fetch hundreds of pages, so each call carries
// an item cap: the tool's optional limit argument, else DefaultListLimit, never
// above MaxListLimit. When the cap is reached the result says truncated:true so
// a caller knows to raise limit or filter.

const (
	// DefaultListLimit is the item cap of a list call that passes no limit.
	DefaultListLimit = 1000
	// MaxListLimit is the largest limit a caller can ask for.
	MaxListLimit = 5000
)

// ListLimit is embedded in the input of a list tool. The tool returns every
// page up to Limit items.
type ListLimit struct {
	Limit int `json:"limit,omitempty" jsonschema:"optional cap on returned items; every page is fetched up to this many (default 1000, 100 for task, log, event and audit lists; maximum 5000); the result carries truncated:true when more rows exist"`
}

func (l ListLimit) listLimit() int { return l.Limit }

// AdminListInput is the input of an admin list tool that takes no filter.
type AdminListInput struct {
	ListLimit
}

// ListMeta is embedded in the result of every list-like tool. Truncated is true when more rows exist than the
// item cap allowed, so a caller knows to raise limit or filter.
type ListMeta struct {
	Truncated bool `json:"truncated,omitempty" jsonschema:"true when more rows exist than the cap (limit) returned"`
}

// Input variants of the shared id inputs, for the list-like tools that take them.
type AdminIDListInput struct {
	AdminIDInput
	ListLimit
}

type AdminUserIDListInput struct {
	AdminUserIDInput
	ListLimit
}

type QueryListInput struct {
	QueryInput
	ListLimit
}

type InstanceIDListInput struct {
	InstanceIDInput
	ListLimit
}

// DefaultLogLimit is the default item cap of log-like lists (tasks, logs, events, audit), whose rows are many and
// large; a caller raises it with limit.
const DefaultLogLimit = 100

var logLikeTool = regexp.MustCompile(`(task\.list|(^|[._])logs?($|[._])|events|audit)`)

// defaultLimitFor is the item cap of a list tool that was called without limit.
func defaultLimitFor(tool string) int {
	if logLikeTool.MatchString(tool) {
		return DefaultLogLimit
	}
	return DefaultListLimit
}

// listCapOf resolves the item cap for a tool call.
func listCapOf(in any, tool string) int {
	if l, ok := in.(interface{ listLimit() int }); ok {
		n := l.listLimit()
		if n > MaxListLimit {
			return MaxListLimit
		}
		if n > 0 {
			return n
		}
	}
	return defaultLimitFor(tool)
}

// applyListCap trims the first slice field of a list result to cap rows and sets Truncated when there were more.
// It does nothing for a result without a Truncated field (not a list tool). The client was asked for cap+1 rows,
// so a list of exactly cap rows is not reported as truncated.
func applyListCap(out any, limit int) {
	v := reflect.ValueOf(out)
	if v.Kind() != reflect.Ptr || v.Elem().Kind() != reflect.Struct {
		return
	}
	v = v.Elem()
	tr := v.FieldByName("Truncated")
	if !tr.IsValid() || tr.Kind() != reflect.Bool {
		return
	}
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if v.Type().Field(i).Anonymous || f.Kind() != reflect.Slice || !f.CanSet() {
			continue
		}
		if f.Len() > limit {
			f.Set(f.Slice(0, limit))
			tr.SetBool(true)
		}
		if c := v.FieldByName("Count"); c.IsValid() && c.Kind() == reflect.Int && c.CanSet() {
			c.SetInt(int64(f.Len()))
		}
		return
	}
}

// isListResult reports whether a tool's result type can carry Truncated.
func isListResult(t reflect.Type) bool {
	if t.Kind() != reflect.Struct {
		return false
	}
	f, ok := t.FieldByName("Truncated")
	return ok && f.Type.Kind() == reflect.Bool
}
