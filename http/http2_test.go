package http

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// A response that starts before the request body is read must not close an
// HTTP/2 connection: the connection is shared with every other request of the
// client, and "Connection: close" makes Go's HTTP/2 server send a GOAWAY.
func TestHTTP2UnreadBodyKeepsConnection(t *testing.T) {
	env := testEnv{t: t, wait: make(chan struct{})}
	srv := httptest.NewUnstartedServer(NewHandler(env, cmdRoot, originCfg(defaultOrigins)))
	srv.Config.Protocols = new(http.Protocols)
	srv.Config.Protocols.SetHTTP1(true)
	srv.Config.Protocols.SetUnencryptedHTTP2(true)
	var connections atomic.Int32
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	transport := &http.Transport{Protocols: new(http.Protocols)}
	transport.Protocols.SetUnencryptedHTTP2(true)
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}

	call := func() {
		t.Helper()
		// a body that is still open when the response is written
		bodyReader, bodyWriter := io.Pipe()
		defer bodyWriter.Close()
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/reader", bodyReader)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.ProtoMajor != 2 {
			t.Fatalf("expected an HTTP/2 response, got %s", res.Proto)
		}
		if res.StatusCode != http.StatusOK {
			t.Fatalf("expected status 200, got %d", res.StatusCode)
		}
		if _, err := io.ReadAll(res.Body); err != nil {
			t.Fatal(err)
		}
	}

	for range 5 {
		call()
	}
	if n := connections.Load(); n != 1 {
		t.Fatalf("expected every request on one connection, the server saw %d", n)
	}
}

// HTTP/1.x keeps the behavior: without "Connection: close" the server would
// wait for the rest of the request body before the next request.
func TestHTTP1UnreadBodyClosesConnection(t *testing.T) {
	env := testEnv{t: t, wait: make(chan struct{})}
	srv := httptest.NewServer(NewHandler(env, cmdRoot, originCfg(defaultOrigins)))
	defer srv.Close()

	bodyReader, bodyWriter := io.Pipe()
	defer bodyWriter.Close()
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/reader", bodyReader)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if !res.Close {
		t.Fatal("expected the server to close the connection")
	}
}
