package natstest_test

import (
	"errors"
	"net"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/frostyard/hearth/internal/natstest"
)

// waitOpenConns waits, with a bounded timeout, until the server holds want
// connections: the server takes each connection on its own goroutine.
func waitOpenConns(t *testing.T, srv *natstest.Server, want int) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for srv.OpenConns() < want {
		select {
		case <-deadline.C:
			t.Fatalf("the server holds %d connection(s), want %d", srv.OpenConns(), want)
		default:
			runtime.Gosched()
		}
	}
}

// TestCleanupClosesHeldConnection checks the cleanup of 1 test's server: it
// closes the connection that Hold kept waiting, so that a test that ends after
// Hold leaks nothing, and the client reads the end of the stream.
func TestCleanupClosesHeldConnection(t *testing.T) {
	var (
		srv  *natstest.Server
		conn net.Conn
	)
	// The sub-test's server is cleaned up when the sub-test ends, and the
	// connection stays open for the outer test.
	t.Run("server", func(t *testing.T) {
		srv = natstest.Start(t, "notes")
		// The socket keeps every new connection unspliced: the client reads
		// nothing, and it waits.
		srv.Hold()
		var err error
		conn, err = net.Dial("unix", srv.Socket)
		if err != nil {
			t.Fatalf("dial the socket: %v", err)
		}
		// The server takes the connection on its own goroutine.
		waitOpenConns(t, srv, 1)
	})
	if conn == nil {
		t.Fatal("the sub-test opened no connection")
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Errorf("close the connection: %v", err)
		}
	}()

	// The cleanup closed the connection, and the server holds none.
	if got := srv.OpenConns(); got != 0 {
		t.Errorf("the server holds %d connection(s) after its cleanup, want none", got)
	}

	// The client reads the end of the stream within the deadline: an error
	// that is the end of the stream or a closed connection, never a timeout,
	// which would mean the cleanup left the waiting connection open.
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set the read deadline: %v", err)
	}
	if n, err := conn.Read(make([]byte, 1)); err == nil {
		t.Errorf("the connection of a closed server read %d byte(s), want the end of the stream", n)
	} else if errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("the held connection kept reading after the cleanup: the read timed out instead of reaching the end of the stream")
	}

	// Release after the cleanup is harmless: the connection is closed, and there
	// is nothing left to splice.
	srv.Release()
}

// TestDropKeepsHeldConnectionWaitingThenReleaseSplicesIt checks that Drop
// closes only the connections the server spliced: a connection that Hold kept
// waiting stays open and waiting through Drop, and Release splices it, so the
// same socket then reads the server's greeting.
func TestDropKeepsHeldConnectionWaitingThenReleaseSplicesIt(t *testing.T) {
	srv := natstest.Start(t, "notes")
	srv.Hold()
	conn, err := net.Dial("unix", srv.Socket)
	if err != nil {
		t.Fatalf("dial the socket: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	waitOpenConns(t, srv, 1)

	// Drop closes the connections the server spliced. None was spliced, so
	// the held connection must survive Drop and keep waiting.
	srv.Drop()

	// The same socket is still open and still waiting: a bounded read times
	// out with nothing to read, rather than reaching the end of the stream
	// (Drop closed it) or reading a greeting (Drop spliced it early).
	if err := conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond)); err != nil {
		t.Fatalf("set the read deadline: %v", err)
	}
	if n, err := conn.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("after Drop the connection read %d byte(s) with err %v, want it open and waiting (a read timeout)", n, err)
	}

	// Release splices the waiting connection: the same socket now reads the
	// server's greeting. Renew the deadline for the spliced read.
	srv.Release()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set the read deadline: %v", err)
	}
	greeting := make([]byte, 0, 64)
	for len(greeting) < len("INFO ") {
		chunk := make([]byte, 64)
		n, err := conn.Read(chunk)
		if err != nil {
			t.Fatalf("read the greeting after Release: %v", err)
		}
		greeting = append(greeting, chunk[:n]...)
	}
	if string(greeting[:len("INFO ")]) != "INFO " {
		t.Fatalf("the greeting starts with %q, want the NATS INFO greeting", greeting[:len("INFO ")])
	}
}
