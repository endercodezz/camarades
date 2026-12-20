package app

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
)

func TestPublicAddress(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1",
		"0.0.0.0", "224.0.0.1", "198.18.0.1", "::1", "fe80::1", "fc00::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "64:ff9b::a00:1"} {
		if publicAddress(netip.MustParseAddr(raw)) {
			t.Errorf("%s treated as public", raw)
		}
	}
	for _, raw := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111", "::ffff:8.8.8.8", "64:ff9b::808:808"} {
		if !publicAddress(netip.MustParseAddr(raw)) {
			t.Errorf("%s treated as private", raw)
		}
	}
}

func TestProviderDialer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	if _, err := providerDialer(nil).DialContext(context.Background(), "tcp", listener.Addr().String()); !errors.Is(err, errPrivateProvider) {
		t.Fatalf("loopback dial: %v", err)
	}
	c, err := providerDialer([]netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}).DialContext(context.Background(), "tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("allowed network: %v", err)
	}
	c.Close()
}
