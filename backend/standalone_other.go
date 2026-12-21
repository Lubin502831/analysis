//go:build !windows

package main

import "net/http"

// 非 Windows 平台没有"无控制台双击运行"的场景
func standaloneLaunched() bool { return false }

func runStandalone(*http.Server, string) {}
