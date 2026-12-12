//go:build !darwin

package main

// 非 macOS 上没有钥匙串；Windows 以后接 DPAPI。
func keychainGet(service, account string) string { return "" }
