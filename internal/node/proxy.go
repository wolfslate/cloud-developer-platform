package node

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"time"
)

// Proxy forwards one service's traffic to whichever slot is serving. With no
// target it answers 503, so traffic never reaches a release that has not
// passed readiness (KTD2).
type Proxy struct {
	target atomic.Pointer[url.URL]
	rp     *httputil.ReverseProxy
}

// NewProxy returns a proxy with no target.
func NewProxy() *Proxy {
	p := &Proxy{}
	p.rp = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(p.target.Load())
			r.Out.Host = r.In.Host
		},
		// A fresh connection per request and no replay: Go's transport
		// retries a request carrying Idempotency-Key on a failed reused
		// connection, which would turn one client attempt into two (ID34).
		Transport: &http.Transport{
			DisableKeepAlives:     true,
			ResponseHeaderTimeout: 30 * time.Second,
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"bad_gateway","message":"the serving release did not answer"}` + "\n"))
		},
	}
	return p
}

// Set points the proxy at target, or closes it when target is nil.
func (p *Proxy) Set(target *url.URL) { p.target.Store(target) }

// Target is the current target, or nil.
func (p *Proxy) Target() *url.URL { return p.target.Load() }

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.target.Load() == nil {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"no_serving_release","message":"no release is serving"}` + "\n"))
		return
	}
	p.rp.ServeHTTP(w, r)
}
