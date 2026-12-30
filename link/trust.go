package link

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	TrustCheck    byte = 250
	TrustOK       byte = 251
	TrustNeedPair byte = 252
	TrustEnroll   byte = 253
)

type savedIdentity struct {
	CertPEM string `json:"cert_pem"`
	KeyPEM  string `json:"key_pem"`
}

// LoadOrCreateServerTLS persists the receiver's TLS identity so paired senders
// can verify its certificate fingerprint across restarts without re-pairing.
func LoadOrCreateServerTLS(path string) (*tls.Config, error) {
	if path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			var id savedIdentity
			if json.Unmarshal(raw, &id) == nil && id.CertPEM != "" && id.KeyPEM != "" {
				if cert, err := tls.X509KeyPair([]byte(id.CertPEM), []byte(id.KeyPEM)); err == nil {
					return &tls.Config{
						Certificates:           []tls.Certificate{cert},
						MinVersion:             tls.VersionTLS13,
						NextProtos:             []string{Protocol, FileProtocol, ClipboardProtocol, Previous, Legacy},
						SessionTicketsDisabled: true,
					}, nil
				}
			}
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.AddDate(5, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
			if data, err := json.Marshal(savedIdentity{CertPEM: string(certPEM), KeyPEM: string(keyPEM)}); err == nil {
				_ = os.WriteFile(path, data, 0o600)
			}
		}
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		Certificates:           []tls.Certificate{cert},
		MinVersion:             tls.VersionTLS13,
		NextProtos:             []string{Protocol, FileProtocol, ClipboardProtocol, Previous, Legacy},
		SessionTicketsDisabled: true,
	}, nil
}

func peerCertHash(c *tls.Conn) string {
	st := c.ConnectionState()
	if len(st.PeerCertificates) == 0 {
		return ""
	}
	sum := sha256.Sum256(st.PeerCertificates[0].Raw)
	return hex.EncodeToString(sum[:])
}

type trustData struct {
	// Server side: list of hex-encoded 32-byte tokens issued after explicit pairing.
	Tokens []string `json:"tokens,omitempty"`
	// Client side: map of server certificate SHA-256 hex -> paired token hex.
	Peers map[string]string `json:"peers,omitempty"`
}

type TrustStore struct {
	mu   sync.Mutex
	path string
	data trustData
}

func LoadTrustStore(path string) *TrustStore {
	s := &TrustStore{path: path, data: trustData{Peers: map[string]string{}}}
	if path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(raw, &s.data)
		}
	}
	if s.data.Peers == nil {
		s.data.Peers = map[string]string{}
	}
	return s
}

func (s *TrustStore) saveLocked() {
	if s.path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return
	}
	if raw, err := json.MarshalIndent(s.data, "", "  "); err == nil {
		_ = os.WriteFile(s.path, raw, 0o600)
	}
}

func (s *TrustStore) lookupPeer(certHash string) ([]byte, bool) {
	if s == nil || certHash == "" {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tokHex, ok := s.data.Peers[certHash]
	if !ok {
		return nil, false
	}
	tok, err := hex.DecodeString(tokHex)
	if err != nil || len(tok) != 32 {
		return nil, false
	}
	return tok, true
}

func (s *TrustStore) rememberPeer(certHash string, tok []byte) {
	if s == nil || certHash == "" || len(tok) != 32 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Peers[certHash] = hex.EncodeToString(tok)
	s.saveLocked()
}

func (s *TrustStore) hasToken(tok []byte) bool {
	if s == nil || len(tok) != 32 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, savedHex := range s.data.Tokens {
		saved, err := hex.DecodeString(savedHex)
		if err == nil && len(saved) == 32 && subtle.ConstantTimeCompare(saved, tok) == 1 {
			return true
		}
	}
	return false
}

func (s *TrustStore) addToken(tok []byte) {
	if s == nil || len(tok) != 32 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	h := hex.EncodeToString(tok)
	for _, old := range s.data.Tokens {
		if old == h {
			return
		}
	}
	s.data.Tokens = append(s.data.Tokens, h)
	if len(s.data.Tokens) > 16 {
		s.data.Tokens = s.data.Tokens[len(s.data.Tokens)-16:]
	}
	s.saveLocked()
}

// PairTrusted behaves like Pair on first connection, but after both sides
// explicitly confirm the 8-digit code once, future reconnects authenticate
// silently using the pinned server certificate SHA-256 and a random 32-byte token.
// Returns trusted=true when the connection resumed without asking the user.
func PairTrusted(ctx context.Context, c *tls.Conn, server bool, store *TrustStore, ask Confirm) (bool, error) {
	c.SetDeadline(time.Now().Add(6 * time.Second))
	if err := c.HandshakeContext(ctx); err != nil {
		return false, err
	}
	st := c.ConnectionState()
	if !SupportsClipboard(st.NegotiatedProtocol) && st.NegotiatedProtocol != Previous && st.NegotiatedProtocol != Legacy {
		return false, ErrPair
	}
	// Fast-path trusted resume only on Protocol (linkdesk/5) when both sides pass a TrustStore.
	canTrust := store != nil && st.NegotiatedProtocol == Protocol
	if canTrust {
		if !server {
			hash := peerCertHash(c)
			if tok, ok := store.lookupPeer(hash); ok {
				if err := (Frame{Kind: TrustCheck}).Write(c); err != nil {
					return false, err
				}
				if _, err := c.Write(tok); err != nil {
					return false, err
				}
				resp, err := Read(c)
				if err != nil {
					return false, err
				}
				if resp.Kind == TrustOK {
					_ = c.SetDeadline(time.Time{})
					return true, nil
				}
				if resp.Kind != TrustNeedPair {
					return false, ErrPair
				}
			} else {
				if err := (Frame{Kind: TrustNeedPair}).Write(c); err != nil {
					return false, err
				}
			}
		} else {
			first, err := Read(c)
			if err != nil {
				return false, err
			}
			switch first.Kind {
			case TrustCheck:
				var tok [32]byte
				if _, err := io.ReadFull(c, tok[:]); err != nil {
					return false, err
				}
				if store.hasToken(tok[:]) {
					if err := (Frame{Kind: TrustOK}).Write(c); err != nil {
						return false, err
					}
					_ = c.SetDeadline(time.Time{})
					return true, nil
				}
				if err := (Frame{Kind: TrustNeedPair}).Write(c); err != nil {
					return false, err
				}
			case TrustNeedPair:
				// Proceed to normal 8-digit confirmation.
			case Hello:
				// Legacy client sent Hello directly without trust check.
				return false, pairAfterHello(ctx, c, true, store, true, ask)
			default:
				return false, ErrPair
			}
		}
	}
	return false, pairAfterHello(ctx, c, server, store, false, ask)
}

func pairAfterHello(ctx context.Context, c *tls.Conn, server bool, store *TrustStore, serverAlreadyReadHello bool, ask Confirm) error {
	st := c.ConnectionState()
	raw, err := st.ExportKeyingMaterial("EXPORTER-LinkDesk-display-v1", nil, 8)
	if err != nil {
		return err
	}
	number := uint64(raw[0])<<56 | uint64(raw[1])<<48 | uint64(raw[2])<<40 | uint64(raw[3])<<32 |
		uint64(raw[4])<<24 | uint64(raw[5])<<16 | uint64(raw[6])<<8 | uint64(raw[7])
	number %= 100000000
	code := formatPairCode(number)
	if serverAlreadyReadHello {
		if err = (Frame{Kind: Hello}).Write(c); err != nil {
			return err
		}
	} else {
		if err = swap(c, server, Hello); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	until, _ := ctx.Deadline()
	c.SetDeadline(until)
	answer := make(chan bool, 1)
	go func() { answer <- ask(ctx, code) }()
	peer := make(chan error, 2)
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
	// Enroll persistent trust token after explicit mutual confirmation.
	if store != nil && c.ConnectionState().NegotiatedProtocol == Protocol && !serverAlreadyReadHello {
		if server {
			var tok [32]byte
			if _, err := rand.Read(tok[:]); err == nil {
				if err := (Frame{Kind: TrustEnroll}).Write(c); err == nil {
					if _, err := c.Write(tok[:]); err == nil {
						store.addToken(tok[:])
					}
				}
			}
		} else {
			if f, err := Read(c); err == nil && f.Kind == TrustEnroll {
				var tok [32]byte
				if _, err := io.ReadFull(c, tok[:]); err == nil {
					store.rememberPeer(peerCertHash(c), tok[:])
				}
			}
		}
	}
	return c.SetDeadline(time.Time{})
}

func formatPairCode(number uint64) string {
	b := []byte("0000  0000")
	hi, lo := number/10000, number%10000
	for i := 3; i >= 0; i-- {
		b[i] = byte('0' + hi%10)
		hi /= 10
		b[6+i] = byte('0' + lo%10)
		lo /= 10
	}
	return string(b)
}
