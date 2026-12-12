// Package macos provides 100% pure-Go (CGO_ENABLED=0) Objective-C Runtime and
// C framework bindings for macOS 14.0+ via github.com/ebitengine/purego and purego/objc.
//
// Ownership: Agent A (macos-bridge) ONLY.
// Strict Rules:
//  1. Zero cgo (CGO_ENABLED=0) and zero companion .dylib binaries.
//  2. All AppKit bottom-left Y-up and Vision normalized bottom-left coordinates MUST
//     be converted to canonical top-left Y-down coordinates before leaving this package.
//  3. Every objc.NewBlock async callback must call .Copy() and .Release() after completion
//     (or reuse long-lived singletons per signature).
//  4. Wrap synchronous batch ObjC calls in objc_autoreleasePoolPush / Pop.
package macos
