package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

const tracerName = "github.com/claudioed/returns-processing/internal/adapters/inbound/mcp"

// tracedTools bounds the client-chosen tool name used in span names.
var tracedTools = map[string]bool{"get_return": true, "list_returns_by_order": true, "get_disposition_policy": true}

// traceTools gives every tools/call one span, calls the SDK refuses included.
// Error text is never recorded: it echoes the caller's arguments.
func traceTools(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != "tools/call" {
			return next(ctx, method, req)
		}
		name := "unknown"
		if p, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && tracedTools[p.Name] {
			name = p.Name
		}
		ctx, span := otel.Tracer(tracerName).Start(ctx, "mcp.tool "+name)
		defer span.End()
		span.SetAttributes(attribute.String("mcp.tool", name))
		res, err := next(ctx, method, req)
		if call, ok := res.(*mcp.CallToolResult); err != nil || (ok && call != nil && call.IsError) {
			span.SetStatus(codes.Error, "tool call failed")
		}
		return res, err
	}
}
