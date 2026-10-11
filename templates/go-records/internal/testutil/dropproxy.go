package testutil

import (
	"io"
	"net"
	"sync"
	"testing"
)

// DropProxy is a TCP proxy that can lose one response on purpose. When
// armed, it forwards the next connection's request to the server, waits
// until the server starts sending its response, reads what the server sent,
// and closes the client's side without forwarding any of it. The server has
// committed and answered; the client sees the connection drop. That makes
// "committed but the response was lost" deterministic.
type DropProxy struct {
	ln     net.Listener
	target string

	mu      sync.Mutex
	armed   bool
	dropped []byte
	done    chan struct{}
}

// NewDropProxy listens on a loopback port and forwards to target.
func NewDropProxy(t *testing.T, target string) *DropProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &DropProxy{ln: ln, target: target}
	t.Cleanup(func() { _ = ln.Close() })
	go p.serve()
	return p
}

// Addr is the proxy's address.
func (p *DropProxy) Addr() string { return p.ln.Addr().String() }

// DropNextResponse arms the proxy for the next connection. The returned
// channel closes once that response has been swallowed.
func (p *DropProxy) DropNextResponse() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.armed, p.dropped, p.done = true, nil, make(chan struct{})
	return p.done
}

// Dropped returns the response bytes the proxy swallowed.
func (p *DropProxy) Dropped() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dropped
}

func (p *DropProxy) serve() {
	for {
		client, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		drop, done := p.armed, p.done
		p.armed = false
		p.mu.Unlock()
		go p.handle(client, drop, done)
	}
}

func (p *DropProxy) handle(client net.Conn, drop bool, done chan struct{}) {
	defer func() { _ = client.Close() }()
	server, err := net.Dial("tcp", p.target)
	if err != nil {
		return
	}
	defer func() { _ = server.Close() }()
	go func() { _, _ = io.Copy(server, client) }()
	if !drop {
		_, _ = io.Copy(client, server)
		return
	}
	// The handler answers only after its transaction commits, so the first
	// response bytes mean the write is durable. Take what has arrived and
	// drop the client.
	buf := make([]byte, 64<<10)
	n, _ := server.Read(buf)
	p.mu.Lock()
	p.dropped = append([]byte(nil), buf[:n]...)
	p.mu.Unlock()
	if tcp, ok := client.(*net.TCPConn); ok {
		_ = tcp.SetLinger(0) // reset, so the client cannot mistake it for a clean close
	}
	close(done)
}
