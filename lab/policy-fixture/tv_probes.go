//go:build linux

package main

import (
	"context"
	"errors"
	"strconv"
	"time"

	"flint-reality/subscriptions/dohrelay"
	"golang.org/x/net/dns/dnsmessage"
)

func checkTVProbe(args []string) error {
	if len(args) != 2 {
		return errors.New("invalid TV probe")
	}
	kind, port := args[0], args[1]
	portNumber, err := strconv.ParseUint(port, 10, 16)
	if err != nil || portNumber < 1024 {
		return errors.New("invalid TV probe port")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	name := dnsmessage.MustNewName("www.youtube.com.")
	switch kind {
	case "dns-tcp", "dns-udp":
		for _, domain := range []dnsmessage.Name{name, dnsmessage.MustNewName("youtubei.googleapis.com.")} {
			if _, err := dnsExchange(ctx, kind[4:], "127.0.0.1", port, domain, dnsmessage.TypeA); err != nil {
				return err
			}
		}
		return nil
	case "http3":
		return checkTVHTTP3(ctx, port, name)
	default:
		return errors.New("unknown TV probe")
	}
}

func checkTVHTTP3(ctx context.Context, port string, name dnsmessage.Name) error {
	query, err := newDNSQuery(name, dnsmessage.TypeA)
	if err != nil {
		return err
	}
	wire, err := query.Pack()
	if err != nil {
		return err
	}
	transport := dohrelay.Transport(tvDoHProvider)
	defer transport.Close()
	body, err := dohrelay.Exchange(ctx, transport, port, tvDoHProvider, wire)
	if err != nil {
		return err
	}
	_, err = addressFromDNSResponse(query, body)
	return err
}

const tvDoHProvider = "cloudflare-dns.com"
