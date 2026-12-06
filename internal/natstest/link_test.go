package natstest

import (
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"testing"
	"time"
)

// waitWaiting waits, with a bounded timeout, until the fixture keeps want
// connections waiting for Release: the server takes each connection of the
// socket on its own goroutine.
func waitWaiting(t *testing.T, s *Server, want int) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		got := len(s.waiting)
		s.mu.Unlock()
		if got >= want {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("the fixture keeps %d connection(s) waiting, want %d", got, want)
		default:
			runtime.Gosched()
		}
	}
}

// TestForgetBeforeSplice makes a cleanup come between the moment that start
// publishes a link's server connection and the start of its splice: the splice
// must end at once, and the client must read the end of the stream, with no
// panic.
func TestForgetBeforeSplice(t *testing.T) {
	s := Start(t, "notes")
	forgot := make(chan struct{})
	s.mu.Lock()
	s.beforeSplice = func(l *link) {
		s.forget(l)
		close(forgot)
	}
	s.mu.Unlock()
	conn, err := net.Dial("unix", s.Socket)
	if err != nil {
		t.Fatalf("dial the socket: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	<-forgot
	if _, err := conn.Read(make([]byte, 1)); err == nil {
		t.Fatal("the client read from a link that the server forgot")
	}
	if got := s.OpenConns(); got != 0 {
		t.Errorf("the server holds %d connection(s), want none", got)
	}
}

// TestForgetBeforeStart forgets a link before start makes its server
// connection, as a Drop that comes first does: start must close the server's
// connection, and must not publish it.
func TestForgetBeforeStart(t *testing.T) {
	s := Start(t, "notes")
	client, peer := net.Pipe()
	t.Cleanup(func() { _ = peer.Close() })
	l := &link{client: client}
	s.mu.Lock()
	s.links[l] = true
	s.mu.Unlock()
	s.forget(l)
	s.start(l)
	s.mu.Lock()
	server := l.server
	s.mu.Unlock()
	if server != nil {
		t.Error("start published a server connection for a link that was forgotten")
	}
	if got := s.OpenConns(); got != 0 {
		t.Errorf("the server holds %d connection(s), want none", got)
	}
}

// TestCleanupClosesHeldConnection checks the cleanup of 1 test's server: it
// closes the connection that Hold kept waiting, so that a test that ends after
// Hold leaks nothing, and the client reads the end of the stream.
//
// The test keeps the exact held link, and the client's connection, reachable
// through the checked read: when the cleanup leaks the link, the garbage
// collector's finalizer must not close it and turn the leak into a pass.
func TestCleanupClosesHeldConnection(t *testing.T) {
	var (
		srv  *Server
		conn net.Conn
		held *link
		// setupDone records that the setup sub-test's body ran to its end:
		// a sub-name filter skips the body and still reports success, so
		// the outer test must not trust t.Run's true alone.
		setupDone bool
	)
	// The parent test owns the client connection: the sub-test registers its
	// close with the parent as soon as the dial yields it, so a failed setup
	// leaks nothing, and a successful one keeps the connection open through
	// the sub-test's cleanup and the outer checked read.
	parent := t
	// The sub-test's server is cleaned up when the sub-test ends, and the
	// connection stays open for the outer test.
	if !t.Run("server", func(t *testing.T) {
		srv = Start(t, "notes")
		// The socket keeps every new connection unspliced: the client reads
		// nothing, and it waits.
		srv.Hold()
		var err error
		conn, err = net.Dial("unix", srv.Socket)
		if err != nil {
			t.Fatalf("dial the socket: %v", err)
		}
		parent.Cleanup(func() {
			if err := conn.Close(); err != nil {
				parent.Errorf("close the connection: %v", err)
			}
		})
		// The fixture owns the connection as its 1 waiting link, with none
		// spliced, and the outer test keeps that exact link through the
		// checked read.
		waitWaiting(t, srv, 1)
		srv.mu.Lock()
		if got := len(srv.waiting); got != 1 {
			srv.mu.Unlock()
			t.Fatalf("the fixture keeps %d connection(s) waiting, want the 1 held connection", got)
		}
		held = srv.waiting[0]
		srv.mu.Unlock()
		// The connection is unspliced, so a bounded read times out with
		// nothing to read: Hold is in effect for the connection whose cleanup
		// the outer test then checks.
		if err := conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
			t.Fatalf("set the read deadline: %v", err)
		}
		if n, err := conn.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("before the cleanup the held connection read %d byte(s) with err %v, want it still waiting (a read timeout)", n, err)
		}
		setupDone = true
	}) {
		// The parent's cleanup already owns the connection, whatever the
		// sub-test reached: the outer checked read would only add noise, so
		// stop here even when both references were captured.
		t.Fatal("the setup sub-test failed")
	}
	if !setupDone {
		// A sub-name filter (go test -run 'A$/b') can skip the sub-test's
		// body and still report success: nothing was set up, so say so
		// instead of dereferencing the references the body never set.
		t.Fatal("the setup sub-test never ran: a sub-name filter skipped it, so the server, the connection and the held link were never set up")
	}
	defer runtime.KeepAlive(conn)
	defer runtime.KeepAlive(held)
	defer runtime.KeepAlive(srv)

	// The cleanup closed the connection, and the server holds none.
	if got := srv.OpenConns(); got != 0 {
		t.Errorf("the server holds %d connection(s) after its cleanup, want none", got)
	}

	// The client reads the end of the stream within the deadline: a zero-byte
	// read whose error is io.EOF or a closed connection. A timeout means the
	// cleanup left the waiting connection open, and any other error is not the
	// end of the stream.
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set the read deadline: %v", err)
	}
	n, err := conn.Read(make([]byte, 1))
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		t.Errorf("the held connection kept reading after the cleanup: the read timed out instead of reaching the end of the stream")
	case n != 0:
		t.Errorf("the connection of a closed server read %d byte(s), want a zero-byte read at the end of the stream", n)
	case !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed):
		t.Errorf("the connection of a closed server ended with err %v, want the end of the stream (io.EOF) or a closed connection", err)
	}

	// Release after the cleanup is harmless: the connection is closed, and there
	// is nothing left to splice.
	srv.Release()
}
