package core

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"testing"
	"time"
)

func selfSignedTLS(t *testing.T) (server *tls.Config, client *tls.Config) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "neta-test"},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	server = &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}},
		MinVersion:   tls.VersionTLS13,
	}
	client = &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS13}
	return server, client
}

func TestTLSThroughPluggableListenerAndDialer(t *testing.T) {
	serverTLS, clientTLS := selfSignedTLS(t)
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := startEchoServer(t, WithServerListener(tls.NewListener(tcp, serverTLS)))

	dialer := &tls.Dialer{Config: clientTLS}
	client := connectTestClient(t, server, "tls-client", WithClientDialer(dialer.DialContext))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	response, err := client.Request(ctx, []byte("secure"))
	if err != nil || string(response.Payload) != "secure" {
		t.Fatalf("Request over TLS = %+v, %v", response, err)
	}
	session, _ := client.CurrentSession()
	if _, ok := session.conn.(*tls.Conn); !ok {
		t.Fatalf("client connection is %T; want *tls.Conn", session.conn)
	}
}

func TestPluggableTransportConfigValidation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, err = NewServer(WithServerListener(listener), WithServerListenAddress("127.0.0.1:0"))
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("listener plus address = %v; want ErrInvalidConfig", err)
	}
	if _, err := NewServer(WithServerListener(listener)); err != nil {
		t.Fatalf("listener only: %v", err)
	}
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", address)
	}
	if _, err := NewClient(WithClientAddress("/tmp/neta.sock"), WithClientSystemID("u"), WithClientDialer(dial)); err != nil {
		t.Fatalf("custom dialer with non-TCP address: %v", err)
	}
	if _, err := NewClient(WithClientAddress("/tmp/neta.sock"), WithClientSystemID("u")); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("non-TCP address without dialer = %v; want ErrInvalidConfig", err)
	}
}
