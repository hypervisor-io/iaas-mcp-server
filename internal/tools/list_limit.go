package tools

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
	Limit int `json:"limit,omitempty" jsonschema:"optional cap on returned items; every page is fetched up to this many (default 1000, maximum 5000); the result carries truncated:true when the cap was reached"`
}

func (l ListLimit) listLimit() int { return l.Limit }

// AdminListInput is the input of an admin list tool that takes no filter.
type AdminListInput struct {
	ListLimit
}

// listCapOf resolves the item cap for a tool input.
func listCapOf(in any) int {
	if l, ok := in.(interface{ listLimit() int }); ok {
		n := l.listLimit()
		if n > MaxListLimit {
			return MaxListLimit
		}
		if n > 0 {
			return n
		}
	}
	return DefaultListLimit
}

func (r *AdminListResult) capReached(limit int) {
	r.Truncated = limit > 0 && r.Count >= limit
}

func (r *ItemsResult) capReached(limit int) {
	r.Truncated = limit > 0 && r.Count >= limit
}
