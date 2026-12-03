// Package acmesupport embeds the tracked, secret-free brand package (config,
// prompts, seed data and staff notes) and the web widget, so the server binary
// and the WebAssembly build ship the same files.
package acmesupport

import "embed"

// Brand holds configs/, prompts/ and data/.
//
//go:embed configs prompts data
var Brand embed.FS

// Web holds the demo page, widget and inspector.
//
//go:embed web
var Web embed.FS
