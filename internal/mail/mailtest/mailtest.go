// Package mailtest är en e-postserver i minnet för testerna: IMAP och
// SMTP med TLS, en användare och några mappar.
package mailtest

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

const (
	Address  = "bo@example.com"
	Password = "app-losen-1234-abcd"
)

// Sent är ett brev som SMTP-servern tog emot.
type Sent struct {
	From string
	To   []string
	Raw  string
}

type Server struct {
	IMAPPort, SMTPPort int
	TLS                *tls.Config // för klienten: litar på testets certifikat
	User               *imapmemserver.User

	mu   sync.Mutex
	sent []Sent
}

// Sent ger breven som har skickats genom servern.
func (s *Server) Sent() []Sent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Sent(nil), s.sent...)
}

// Deliver lägger ett brev i en mapp, som om det hade kommit med posten.
func (s *Server) Deliver(t *testing.T, folder, raw string) {
	t.Helper()
	data := []byte(raw)
	if _, err := s.User.Append(folder, literal{bytes.NewReader(data), int64(len(data))}, &imap.AppendOptions{Time: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

type literal struct {
	*bytes.Reader
	size int64
}

func (l literal) Size() int64 { return l.size }

func New(t *testing.T) *Server {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{"localhost"}, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	serverTLS := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	s := &Server{TLS: &tls.Config{RootCAs: pool}}

	s.User = imapmemserver.NewUser(Address, Password)
	for name, use := range map[string]imap.MailboxAttr{"INBOX": "", "Skickat": imap.MailboxAttrSent, "Papperskorg": imap.MailboxAttrTrash, "Arkiv": imap.MailboxAttrArchive} {
		var options *imap.CreateOptions
		if use != "" {
			options = &imap.CreateOptions{SpecialUse: []imap.MailboxAttr{use}}
		}
		if err := s.User.Create(name, options); err != nil {
			t.Fatal(err)
		}
	}
	mem := imapmemserver.New()
	mem.AddUser(s.User)
	imapSrv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:   imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {}},
		Logger: quiet{},
	})
	imapLn, err := tls.Listen("tcp", "127.0.0.1:0", serverTLS)
	if err != nil {
		t.Fatal(err)
	}
	go imapSrv.Serve(imapLn)
	t.Cleanup(func() { imapSrv.Close() })
	s.IMAPPort = imapLn.Addr().(*net.TCPAddr).Port

	smtpSrv := smtp.NewServer(smtp.BackendFunc(func(*smtp.Conn) (smtp.Session, error) { return &session{srv: s}, nil }))
	smtpSrv.Domain, smtpSrv.TLSConfig, smtpSrv.ErrorLog = "localhost", serverTLS, quiet{}
	smtpLn, err := net.Listen("tcp", "127.0.0.1:0") // STARTTLS, som port 587
	if err != nil {
		t.Fatal(err)
	}
	go smtpSrv.Serve(smtpLn)
	t.Cleanup(func() { smtpSrv.Close() })
	s.SMTPPort = smtpLn.Addr().(*net.TCPAddr).Port
	return s
}

type quiet struct{}

func (quiet) Printf(string, ...any) {}
func (quiet) Println(...any)        {}

type session struct {
	srv    *Server
	authed bool
	from   string
	to     []string
}

func (s *session) AuthMechanisms() []string { return []string{sasl.Plain} }
func (s *session) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, username, password string) error {
		if username != Address || password != Password {
			return errors.New("fel lösenord")
		}
		s.authed = true
		return nil
	}), nil
}
func (s *session) Reset()        { s.from, s.to = "", nil }
func (s *session) Logout() error { return nil }
func (s *session) Mail(from string, _ *smtp.MailOptions) error {
	if !s.authed {
		return smtp.ErrAuthRequired
	}
	s.from = from
	return nil
}
func (s *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	if to == "nej@example.com" {
		return &smtp.SMTPError{Code: 550, Message: "Mottagaren finns inte"}
	}
	s.to = append(s.to, to)
	return nil
}
func (s *session) Data(r io.Reader) error {
	raw, err := io.ReadAll(r)
	s.srv.mu.Lock()
	s.srv.sent = append(s.srv.sent, Sent{From: s.from, To: s.to, Raw: string(raw)})
	s.srv.mu.Unlock()
	return err
}
