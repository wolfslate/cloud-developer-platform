//go:build !drillbad

// Package faults is the incident drill's injected fault. Only a build with
// the drillbad tag (the drill's bad revision, plan KTD6) fails requests; in
// every other build Fail always returns false.
package faults

// Injector decides whether a valid request fails.
type Injector struct{}

// New returns the injector for this build.
func New() *Injector { return &Injector{} }

// Fail never fails a request in a normal build.
func (*Injector) Fail() bool { return false }
