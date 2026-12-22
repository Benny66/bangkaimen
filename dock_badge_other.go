//go:build !darwin

package main

// setDockBadgeLabel 在非 macOS 平台为空实现（Windows/Linux 没有程序坞角标）。
func setDockBadgeLabel(string) {}
