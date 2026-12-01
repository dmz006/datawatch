package llm

import "context"

type runTokenKey struct{}

// WithRunToken names the token a launch puts in its own result lines. It goes
// with the launch because backends are shared between sessions.
func WithRunToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, runTokenKey{}, token)
}

// RunToken is the token of this launch, or "".
func RunToken(ctx context.Context) string {
	token, _ := ctx.Value(runTokenKey{}).(string)
	return token
}

// RunMark ends a result line of the run that token names.
func RunMark(token string) string {
	if token == "" {
		return ""
	}
	return " [run " + token + "]"
}
