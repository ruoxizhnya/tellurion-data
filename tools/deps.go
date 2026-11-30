//go:build tools

// Package tools 只承载构建期依赖的 import 锚点，不参与编译产物。
// parquet-go 的版本由 ADR-051 钉死；此文件保证 `go mod tidy` 不会在
// internal/lake 落地前把该依赖从 go.mod 移除。
package tools

import _ "github.com/parquet-go/parquet-go"
