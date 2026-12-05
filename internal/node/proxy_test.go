package node

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestProxyRefusesWithoutTargetAndSwitches(t *testing.T) {
	p := NewProxy()
	front := httptest.NewServer(p)
	defer front.Close()
	resp, err := http.Get(front.URL + "/v1/records/1")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 503 {
		t.Fatalf("no target: %d", resp.StatusCode)
	}
	for _, name := range []string{"a", "b"} {
		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, name) }))
		defer backend.Close()
		u, _ := url.Parse(backend.URL)
		p.Set(u)
		resp, err := http.Get(front.URL + "/")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if string(b) != name {
			t.Fatalf("after switching to %s got %q", name, b)
		}
	}
}

// The backend answers the first request on each connection and drops the
// connection on the second without answering: the case in which Go's
// transport replays a request carrying Idempotency-Key on a new connection.
// Each client request must reach the backend exactly once (ID34); with
// keep-alives on, the second request would be sent twice.
func TestProxyNeverRetries(t *testing.T) {
	var seen atomic.Int32
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				br := bufio.NewReader(c)
				for n := 1; ; n++ {
					req, err := http.ReadRequest(br)
					if err != nil {
						return
					}
					seen.Add(1)
					_, _ = io.Copy(io.Discard, req.Body)
					if n > 1 {
						return // drop the reused connection without answering
					}
					_, _ = io.WriteString(c, "HTTP/1.1 201 Created\r\nContent-Length: 2\r\n\r\nok")
				}
			}(c)
		}
	}()
	p := NewProxy()
	u, _ := url.Parse("http://" + ln.Addr().String())
	p.Set(u)
	front := httptest.NewServer(p)
	defer front.Close()
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	for i := 0; i < 3; i++ {
		req, _ := http.NewRequest(http.MethodPost, front.URL+"/v1/records", strings.NewReader(`{"a":1}`))
		req.Header.Set("Idempotency-Key", "k")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("request %d: status %d", i, resp.StatusCode)
		}
	}
	if n := seen.Load(); n != 3 {
		t.Fatalf("the backend saw %d requests for 3 client requests", n)
	}
}
