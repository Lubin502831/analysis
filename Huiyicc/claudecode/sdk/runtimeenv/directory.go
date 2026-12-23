package runtimeenv

import "context"

type directoryKey struct{}

// WithWorkingDirectory supplies an explicit subprocess directory without chdir.
func WithWorkingDirectory(ctx context.Context, cwd string) context.Context {
	return context.WithValue(ctx, directoryKey{}, cwd)
}

func WorkingDirectory(ctx context.Context) string {
	cwd, _ := ctx.Value(directoryKey{}).(string)
	return cwd
}
