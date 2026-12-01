package relayclient

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
)

func TestSafeStorageDialContextFiltersDisallowedDualStackIPs(t *testing.T) {
	ulaFakeIP := netip.MustParseAddr("fd27:712::c612:efe")
	ipv4FakeIP := netip.MustParseAddr("198.18.14.254")
	publicIPv4 := netip.MustParseAddr("203.0.113.10")
	loopbackIP := netip.MustParseAddr("127.0.0.1")

	t.Run("skips IPv6 ULA fake-IP and dials allowed IPv4", func(t *testing.T) {
		var dialed []string
		c1, c2 := net.Pipe()
		defer func() { _ = c1.Close() }()
		defer func() { _ = c2.Close() }()

		dialFn := safeStorageDialContextWith(
			false,
			func(_ context.Context, _, _ string) ([]netip.Addr, error) {
				return []netip.Addr{ulaFakeIP, ipv4FakeIP}, nil
			},
			func(_ context.Context, _, addr string) (net.Conn, error) {
				dialed = append(dialed, addr)
				return c1, nil
			},
		)

		conn, err := dialFn(context.Background(), "tcp", "bucket.cos.ap-shanghai.myqcloud.com:443")
		if err != nil {
			t.Fatalf("expected dial to succeed via allowed IPv4, got err=%v", err)
		}
		if conn != c1 {
			t.Fatalf("unexpected conn returned")
		}
		if len(dialed) != 1 || dialed[0] != "198.18.14.254:443" {
			t.Fatalf("expected only allowed IPv4 to be dialed, got %v", dialed)
		}
	})

	t.Run("skips loopback and private IPs when a public IP is also present", func(t *testing.T) {
		var dialed []string
		c1, c2 := net.Pipe()
		defer func() { _ = c1.Close() }()
		defer func() { _ = c2.Close() }()

		dialFn := safeStorageDialContextWith(
			false,
			func(_ context.Context, _, _ string) ([]netip.Addr, error) {
				return []netip.Addr{loopbackIP, ulaFakeIP, publicIPv4}, nil
			},
			func(_ context.Context, _, addr string) (net.Conn, error) {
				dialed = append(dialed, addr)
				return c1, nil
			},
		)

		conn, err := dialFn(context.Background(), "tcp", "storage.example.com:443")
		if err != nil {
			t.Fatalf("expected dial to succeed via public IPv4, got err=%v", err)
		}
		if conn != c1 {
			t.Fatalf("unexpected conn returned")
		}
		if len(dialed) != 1 || dialed[0] != "203.0.113.10:443" {
			t.Fatalf("expected only public IPv4 to be dialed, got %v", dialed)
		}
	})

	t.Run("blocks when all resolved IPs are disallowed", func(t *testing.T) {
		var dialed []string
		dialFn := safeStorageDialContextWith(
			false,
			func(_ context.Context, _, _ string) ([]netip.Addr, error) {
				return []netip.Addr{ulaFakeIP, loopbackIP}, nil
			},
			func(_ context.Context, _, addr string) (net.Conn, error) {
				dialed = append(dialed, addr)
				return nil, errors.New("should not dial")
			},
		)

		_, err := dialFn(context.Background(), "tcp", "storage.example.com:443")
		var re *Error
		if !errors.As(err, &re) {
			t.Fatalf("expected *Error, got %T %v", err, err)
		}
		if re.Code != "invalid_storage_url" || re.diagnosticCode != "address_blocked" || re.blockedIP != ulaFakeIP {
			t.Fatalf("unexpected error: code=%q diag=%q blocked=%v", re.Code, re.diagnosticCode, re.blockedIP)
		}
		if len(dialed) != 0 {
			t.Fatalf("expected 0 dials for all-blocked DNS, got %v", dialed)
		}
	})

	t.Run("does not fall back to blocked IP when allowed IP dial fails", func(t *testing.T) {
		var dialed []string
		dialErr := errors.New("connection refused")
		dialFn := safeStorageDialContextWith(
			false,
			func(_ context.Context, _, _ string) ([]netip.Addr, error) {
				return []netip.Addr{ulaFakeIP, ipv4FakeIP}, nil
			},
			func(_ context.Context, _, addr string) (net.Conn, error) {
				dialed = append(dialed, addr)
				return nil, dialErr
			},
		)

		_, err := dialFn(context.Background(), "tcp", "storage.example.com:443")
		if !errors.Is(err, dialErr) {
			t.Fatalf("expected dial error %v, got %v", dialErr, err)
		}
		if len(dialed) != 1 || dialed[0] != "198.18.14.254:443" {
			t.Fatalf("expected only allowed IP to be attempted, got %v", dialed)
		}
	})

	t.Run("still blocks direct private IP literal", func(t *testing.T) {
		var dialed []string
		dialFn := safeStorageDialContextWith(
			false,
			func(_ context.Context, _, _ string) ([]netip.Addr, error) {
				t.Fatal("lookup should not be called for IP literal")
				return nil, nil
			},
			func(_ context.Context, _, addr string) (net.Conn, error) {
				dialed = append(dialed, addr)
				return nil, errors.New("should not dial")
			},
		)

		_, err := dialFn(context.Background(), "tcp", "[fd27:712::c612:efe]:443")
		var re *Error
		if !errors.As(err, &re) || re.diagnosticCode != "address_blocked" || re.blockedIP != ulaFakeIP {
			t.Fatalf("expected address_blocked for ULA literal, got %v", err)
		}
		if len(dialed) != 0 {
			t.Fatalf("expected 0 dials, got %v", dialed)
		}
	})
}
