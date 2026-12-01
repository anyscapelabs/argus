package tools

import (
	"context"
	"encoding/json"
)

type Terminal struct{ Bash }

func (Terminal) Name() string { return "terminal" }
func (t Terminal) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	return t.Bash.Run(ctx, input, tc)
}
