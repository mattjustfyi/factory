package main

import (
	"net"
	"net/http"
	"testing"
)

// The same port has to answer Kubernetes' health checks (HTTP/1.1) and
// Restate (unencrypted HTTP/2).
func TestServerSpeaksBothProtocols(t *testing.T) {
	srv, err := newServer("", fakeGraph{})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })

	for want, set := range map[int]func(*http.Protocols){
		1: func(p *http.Protocols) { p.SetHTTP1(true) },
		2: func(p *http.Protocols) { p.SetUnencryptedHTTP2(true) },
	} {
		var protocols http.Protocols
		set(&protocols)
		client := &http.Client{Transport: &http.Transport{Protocols: &protocols}}
		resp, err := client.Get("http://" + ln.Addr().String() + "/health")
		if err != nil {
			t.Fatalf("HTTP/%d: %v", want, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.ProtoMajor != want {
			t.Errorf("HTTP/%d: got HTTP/%d, %s", want, resp.ProtoMajor, resp.Status)
		}
	}
}
