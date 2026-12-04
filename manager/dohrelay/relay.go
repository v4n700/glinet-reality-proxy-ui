// Package dohrelay forwards ordinary DNS to an HTTP/3 resolver through a
// dedicated loopback Xray inbound. It never falls back to the system resolver.
package dohrelay

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go/http3"
	"golang.org/x/net/dns/dnsmessage"
)

type Counters struct {
	Received, UpstreamOK, UpstreamError, Writes, Busy uint64
}

type Relay struct {
	cancel                                            context.CancelFunc
	done                                              chan struct{}
	received, upstreamOK, upstreamError, writes, busy atomic.Uint64
}

func (r *Relay) Counters() Counters {
	return Counters{r.received.Load(), r.upstreamOK.Load(), r.upstreamError.Load(), r.writes.Load(), r.busy.Load()}
}

func (r *Relay) Done() <-chan struct{} { return r.done }

func (r *Relay) Close() {
	r.cancel()
	<-r.done
}

func Transport(host string) *http3.Transport {
	return &http3.Transport{TLSClientConfig: &tls.Config{
		ServerName: host, MinVersion: tls.VersionTLS13,
	}}
}

func Exchange(ctx context.Context, transport http.RoundTripper, port, host string, wire []byte) ([]byte, error) {
	var query dnsmessage.Message
	if query.Unpack(wire) != nil || query.Response || len(query.Questions) != 1 {
		return nil, errors.New("invalid DNS query")
	}
	payload := append([]byte(nil), wire...)
	payload[0], payload[1] = 0, 0
	target := "https://" + net.JoinHostPort("127.0.0.1", port) + "/dns-query?dns=" +
		base64.RawURLEncoding.EncodeToString(payload)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	request.Host = host
	request.Header.Set("Accept", "application/dns-message")
	response, err := transport.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.ProtoMajor != 3 || response.StatusCode != http.StatusOK ||
		response.Header.Get("Content-Type") != "application/dns-message" {
		return nil, errors.New("unexpected HTTP/3 DNS response")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 4097))
	if err != nil {
		return nil, err
	}
	var answer dnsmessage.Message
	if len(body) > 4096 || answer.Unpack(body) != nil || answer.ID != 0 || !answer.Response ||
		len(answer.Questions) != 1 || answer.Questions[0] != query.Questions[0] {
		return nil, errors.New("invalid DoH response")
	}
	body[0], body[1] = wire[0], wire[1]
	return body, nil
}

func Start(ctx context.Context, address, upstreamPort, host string) (*Relay, error) {
	udp, err := net.ListenPacket("udp4", address)
	if err != nil {
		return nil, err
	}
	tcp, err := net.Listen("tcp4", address)
	if err != nil {
		_ = udp.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	r := &Relay{cancel: cancel, done: make(chan struct{})}
	transport := Transport(host)
	go func() {
		<-ctx.Done()
		_ = udp.Close()
		_ = tcp.Close()
		_ = transport.Close()
		close(r.done)
	}()
	slots := make(chan struct{}, 16)
	forward := func(wire []byte) ([]byte, error) {
		r.received.Add(1)
		query, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		reply, err := Exchange(query, transport, upstreamPort, host, wire)
		if err == nil {
			r.upstreamOK.Add(1)
		} else {
			r.upstreamError.Add(1)
		}
		return reply, err
	}
	go func() {
		defer cancel()
		var buffer [4096]byte
		for {
			size, peer, err := udp.ReadFrom(buffer[:])
			if err != nil {
				return
			}
			select {
			case slots <- struct{}{}:
				packet := append([]byte(nil), buffer[:size]...)
				go func() {
					defer func() { <-slots }()
					if reply, err := forward(packet); err == nil {
						if _, err := udp.WriteTo(reply, peer); err == nil {
							r.writes.Add(1)
						}
					}
				}()
			default:
				r.busy.Add(1)
			}
		}
	}()
	go func() {
		defer cancel()
		for {
			connection, err := tcp.Accept()
			if err != nil {
				return
			}
			select {
			case slots <- struct{}{}:
				go func() {
					defer func() { <-slots; connection.Close() }()
					for ctx.Err() == nil {
						_ = connection.SetDeadline(time.Now().Add(6 * time.Second))
						packet, err := ReadFrame(connection)
						if err != nil {
							return
						}
						reply, err := forward(packet)
						if err != nil || WriteFrame(connection, reply) != nil {
							return
						}
						r.writes.Add(1)
					}
				}()
			default:
				r.busy.Add(1)
				_ = connection.Close()
			}
		}
	}()
	return r, nil
}

func ReadFrame(reader io.Reader) ([]byte, error) {
	var size [2]byte
	if _, err := io.ReadFull(reader, size[:]); err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint16(size[:])
	if length < 12 || length > 4096 {
		return nil, errors.New("invalid DNS frame size")
	}
	packet := make([]byte, length)
	_, err := io.ReadFull(reader, packet)
	return packet, err
}

func WriteFrame(writer io.Writer, packet []byte) error {
	frame := binary.BigEndian.AppendUint16(make([]byte, 0, len(packet)+2), uint16(len(packet)))
	_, err := writer.Write(append(frame, packet...))
	return err
}
