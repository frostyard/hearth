package natstest_test

import (
	"errors"
	"io"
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
	defer runtime.KeepAlive(conn)
	defer runtime.KeepAlive(srv)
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
	if got := srv.OpenConns(); got != 1 {
		t.Errorf("after Drop the server holds %d connection(s), want the same 1 held connection", got)
	}

	// Release splices the waiting connection: the same socket now reads the
	// server's greeting. Renew the deadline for the spliced read.
	srv.Release()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set the read deadline: %v", err)
	}
	var greeting [len("INFO ")]byte
	if _, err := io.ReadFull(conn, greeting[:]); err != nil {
		t.Fatalf("read the greeting after Release: %v", err)
	}
	if string(greeting[:]) != "INFO " {
		t.Fatalf("the greeting starts with %q, want the NATS INFO greeting", greeting[:])
	}
}
