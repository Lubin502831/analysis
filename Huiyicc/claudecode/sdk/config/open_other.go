//go:build !unix

package config

import "os"

func openSettings(path string) (*os.File, error) { return os.Open(path) }
