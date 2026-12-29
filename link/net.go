// Package link contains the shared, platform-independent parts of LinkDesk.
package link

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"sort"
	"time"
)

const Port = 48571
const Protocol = "linkdesk/5"
const FileProtocol = "linkdesk/4"
const ClipboardProtocol = "linkdesk/3"
const Previous = "linkdesk/2"
const Legacy = "linkdesk/1"

func SupportsClipboard(protocol string) bool {
	return SupportsFiles(protocol) || protocol == ClipboardProtocol
}
func SupportsFiles(protocol string) bool { return protocol == Protocol || protocol == FileProtocol }

const (
	Hello byte = 1 + iota
	Accepted
	Ready
	Ping
	Pong
	Enter
	Leave
	Motion
	Button
	Scroll
	Key
	Return
)

// Clipboard and file data follow a fixed 9-byte header.
type Frame struct {
	Kind byte
	X, Y int32
}

func (m Frame) Bytes() [9]byte {
	var b [9]byte
	b[0] = m.Kind
	binary.BigEndian.PutUint32(b[1:], uint32(m.X))
	binary.BigEndian.PutUint32(b[5:], uint32(m.Y))
	return b
}
func (m Frame) Write(w io.Writer) error {
	b := m.Bytes()
	_, err := w.Write(b[:])
	return err
}
func Read(r io.Reader) (Frame, error) {
	var b [9]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return Frame{}, err
	}
	return Frame{b[0], int32(binary.BigEndian.Uint32(b[1:])), int32(binary.BigEndian.Uint32(b[5:]))}, nil
}

func ServerTLS() (*tls.Config, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	raw, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}},
		MinVersion: tls.VersionTLS13, NextProtos: []string{Protocol, FileProtocol, ClipboardProtocol, Previous, Legacy}, SessionTicketsDisabled: true}, nil
}

func ClientTLS() *tls.Config {
	// No CA is involved. Both users must compare a TLS exporter value on
	// the two physical screens before the session accepts any input.
	return &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13, NextProtos: []string{Protocol, FileProtocol, ClipboardProtocol, Previous, Legacy}, SessionTicketsDisabled: true}
}

var ErrPair = errors.New("pairing declined or expired")

type Confirm func(context.Context, string) bool

// Pair authenticates this one connection. The comparison number is never sent.
// Neither side can move on until its own UI has explicitly accepted this request.
func Pair(ctx context.Context, c *tls.Conn, server bool, ask Confirm) error {
	c.SetDeadline(time.Now().Add(6 * time.Second))
	if err := c.HandshakeContext(ctx); err != nil {
		return err
	}
	st := c.ConnectionState()
	if !SupportsClipboard(st.NegotiatedProtocol) && st.NegotiatedProtocol != Previous && st.NegotiatedProtocol != Legacy {
		return ErrPair
	}
	raw, err := st.ExportKeyingMaterial("EXPORTER-LinkDesk-display-v1", nil, 8)
	if err != nil {
		return err
	}
	number := binary.BigEndian.Uint64(raw) % 100000000
	code := fmt.Sprintf("%04d  %04d", number/10000, number%10000)
	if err = swap(c, server, Hello); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	until, _ := ctx.Deadline()
	c.SetDeadline(until)
	answer := make(chan bool, 1)
	go func() { answer <- ask(ctx, code) }()
	peer := make(chan error, 2)
	// Keep reading after an early confirmation. If that machine cancels,
	// dismiss the other pending dialog without waiting for the full timeout.
	go func() {
		for _, k := range []byte{Accepted, Ready} {
			e := expect(c, k)
			peer <- e
			if e != nil {
				return
			}
		}
	}()
	confirmed, received := false, 0
	for !confirmed || received == 0 {
		select {
		case <-ctx.Done():
			return ErrPair
		case ok := <-answer:
			if !ok {
				return ErrPair
			}
			if err = (Frame{Kind: Accepted}).Write(c); err != nil {
				return err
			}
			confirmed = true
		case e := <-peer:
			if e != nil {
				return e
			}
			received++
		}
	}
	c.SetDeadline(minTime(until, time.Now().Add(4*time.Second)))
	if err = (Frame{Kind: Ready}).Write(c); err != nil {
		return err
	}
	if received < 2 {
		select {
		case <-ctx.Done():
			return ErrPair
		case e := <-peer:
			if e != nil {
				return e
			}
		}
	}
	return c.SetDeadline(time.Time{})
}
func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func expect(r io.Reader, k byte) error {
	f, err := Read(r)
	if err != nil {
		return err
	}
	if f != (Frame{Kind: k}) {
		return ErrPair
	}
	return nil
}
func swap(c net.Conn, server bool, k byte) error {
	f := Frame{Kind: k}
	if server {
		if err := expect(c, k); err != nil {
			return err
		}
		return f.Write(c)
	}
	if err := f.Write(c); err != nil {
		return err
	}
	return expect(c, k)
}

func Local(ip net.IP) bool {
	return ip.To4() != nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

func Networks() []*net.IPNet {
	var out []*net.IPNet
	list, _ := net.Interfaces()
	for _, nic := range list {
		if nic.Flags&net.FlagUp == 0 || nic.Flags&net.FlagLoopback != 0 || nic.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addresses, _ := nic.Addrs()
		for _, a := range addresses {
			n, ok := a.(*net.IPNet)
			if !ok || !Local(n.IP) || len(n.Mask) != 4 {
				continue
			}
			n.IP = n.IP.To4()
			out = append(out, n)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].IP.IsPrivate() && !out[j].IP.IsPrivate() })
	return out
}
func Addresses() []string {
	var out []string
	for _, n := range Networks() {
		out = append(out, n.IP.String())
	}
	return out
}
