package dohrelay

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/quic-go/quic-go/http3"
	"golang.org/x/net/dns/dnsmessage"
)

func TestExchangeOverHTTP3(t *testing.T) {
	const host = "doh.example.com"
	question := dnsmessage.Question{
		Name: dnsmessage.MustNewName("lookup.example."),
		Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET,
	}
	query := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: 0x1234, RecursionDesired: true},
		Questions: []dnsmessage.Question{question},
	}
	wire, err := query.Pack()
	if err != nil {
		t.Fatal(err)
	}

	certificate := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(certificate.Close)
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	server := &http3.Server{
		TLSConfig: http3.ConfigureTLSConfig(certificate.TLS.Clone()),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			payload, err := base64.RawURLEncoding.DecodeString(r.URL.Query().Get("dns"))
			var request dnsmessage.Message
			if err != nil || request.Unpack(payload) != nil || request.ID != 0 || request.Response ||
				len(request.Questions) != 1 || request.Questions[0] != question ||
				r.ProtoMajor != 3 || r.Method != http.MethodGet || r.URL.Path != "/dns-query" ||
				r.Host != host || r.Header.Get("Accept") != "application/dns-message" {
				t.Error("unexpected DNS-over-HTTPS request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			request.Response = true
			request.Answers = []dnsmessage.Resource{{
				Header: dnsmessage.ResourceHeader{Name: question.Name, Class: question.Class, TTL: 30},
				Body:   &dnsmessage.AResource{A: [4]byte{192, 0, 2, 1}},
			}}
			answer, err := request.Pack()
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/dns-message")
			_, _ = w.Write(answer)
		}),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve(conn)
	}()
	t.Cleanup(func() { _ = server.Close(); <-done })

	roots := x509.NewCertPool()
	roots.AddCert(certificate.Certificate())
	transport := Transport(host)
	transport.TLSClientConfig.RootCAs = roots
	defer transport.Close()
	port := strconv.Itoa(conn.LocalAddr().(*net.UDPAddr).Port)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	reply, err := Exchange(ctx, transport, port, host, wire)
	if err != nil {
		t.Fatal(err)
	}
	var response dnsmessage.Message
	if err := response.Unpack(reply); err != nil || response.ID != query.ID ||
		!response.Response || len(response.Answers) != 1 {
		t.Fatalf("unexpected DNS response: %+v, %v", response, err)
	}
	record, ok := response.Answers[0].Body.(*dnsmessage.AResource)
	if !ok || record.A != [4]byte{192, 0, 2, 1} {
		t.Fatal("unexpected DNS answer")
	}

	// A second connection still has to verify the configured resolver's name.
	wrongHost := Transport("other.invalid")
	wrongHost.TLSClientConfig.RootCAs = roots
	defer wrongHost.Close()
	var hostnameError x509.HostnameError
	if _, err := Exchange(ctx, wrongHost, port, "other.invalid", wire); !errors.As(err, &hostnameError) {
		t.Fatalf("expected a TLS hostname error, got %v", err)
	}
}
