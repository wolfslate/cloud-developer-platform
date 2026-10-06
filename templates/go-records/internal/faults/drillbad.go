//go:build drillbad

// Package faults is the incident drill's injected fault. This file is built
// only with the drillbad tag: the drill's bad revision fails every fourth
// valid request, so it passes readiness and then breaks the SLI.
package faults

import "sync/atomic"

// Injector counts valid requests.
type Injector struct{ n atomic.Int64 }

// New returns the injector for this build.
func New() *Injector { return &Injector{} }

// Fail reports true for every fourth valid request.
func (i *Injector) Fail() bool { return i.n.Add(1)%4 == 0 }
