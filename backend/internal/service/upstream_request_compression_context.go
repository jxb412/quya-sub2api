package service

import "context"

type upstreamRequestCompressionDisabledKey struct{}

// WithUpstreamRequestCompressionDisabled keeps an uncompressed retry from
// being encoded again by a lower-level transport.
func WithUpstreamRequestCompressionDisabled(ctx context.Context) context.Context {
	return context.WithValue(ctx, upstreamRequestCompressionDisabledKey{}, true)
}

// UpstreamRequestCompressionDisabled reports whether this attempt must send
// the original request body without compression.
func UpstreamRequestCompressionDisabled(ctx context.Context) bool {
	disabled, _ := ctx.Value(upstreamRequestCompressionDisabledKey{}).(bool)
	return disabled
}
