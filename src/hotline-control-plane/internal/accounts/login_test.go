package accounts_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/inmemory"
)

const (
	evasPassword = "correct horse battery"
	home         = "192.0.2.7"
)

var errDown = errors.New("the store is down")

var _ = Describe("The setup code", func() {
	It("makes a server admin who can log in", func() {
		sut := forLogins()

		eva, err := sut.SetUp(sut.SetupCode(), "Eva@acme.example", evasPassword)

		Expect(err).NotTo(HaveOccurred())
		Expect(eva.ServerAdmin).To(BeTrue())
		Expect(eva.Email).To(Equal("eva@acme.example"))
		user, _, err := sut.LogIn(home, "eva@acme.example", evasPassword)
		Expect(err).NotTo(HaveOccurred())
		Expect(user).To(Equal(eva))
	})

	It("is refused when it is wrong, or a day old", func() {
		sut := forLogins()
		code := sut.SetupCode()

		_, err := sut.SetUp("wrong", "eva@acme.example", evasPassword)
		Expect(err).To(MatchError(accounts.ErrSetupCode))
		sut.After(24 * time.Hour)
		_, err = sut.SetUp(code, "eva@acme.example", evasPassword)
		Expect(err).To(MatchError(accounts.ErrSetupCode))
	})

	It("works until just before a day is over", func() {
		sut := forLogins()
		code := sut.SetupCode()

		sut.After(24*time.Hour - time.Second)

		_, err := sut.SetUp(code, "eva@acme.example", evasPassword)
		Expect(err).NotTo(HaveOccurred())
	})

	It("is checked before a password is hashed, and hashing is kept for those who have it", func() {
		sut := forLogins()
		gone, leave := context.WithCancel(context.Background())
		leave()

		for range 20 {
			_, err := sut.accounts.SetUp(gone, "wrong", "eva@acme.example", evasPassword)
			Expect(err).To(MatchError(accounts.ErrSetupCode))
		}
	})

	It("is not made once there is a server admin", func() {
		sut := forLoginsOfEva()

		_, err := sut.accounts.NewSetupCode(context.Background())

		Expect(err).To(MatchError(accounts.ErrServerAdminExists))
	})

	It("is left as it was by an email that is none", func() {
		sut := forLogins()
		code := sut.SetupCode()

		_, err := sut.SetUp(code, "eva", evasPassword)
		Expect(err).To(MatchError(accounts.ErrEmail))

		_, err = sut.SetUp(code, "eva@acme.example", evasPassword)
		Expect(err).NotTo(HaveOccurred())
	})

	DescribeTable("takes a password of 15 to 200 characters",
		func(password string, refusal error) {
			sut := forLogins()
			_, err := sut.SetUp(sut.SetupCode(), "eva@acme.example", password)
			if refusal == nil {
				Expect(err).NotTo(HaveOccurred())
			} else {
				Expect(err).To(MatchError(refusal))
			}
		},
		Entry("14", strings.Repeat("ž", 14), accounts.ErrPassword),
		Entry("15", strings.Repeat("ž", 15), nil),
		Entry("200", strings.Repeat("ž", 200), nil),
		Entry("201", strings.Repeat("ž", 201), accounts.ErrPassword),
		Entry("not UTF-8", strings.Repeat("\xff", 20), accounts.ErrPassword),
	)
})

var _ = Describe("Logging in", func() {
	It("takes the email in any case of letters, and gives a new token each time", func() {
		sut := forLoginsOfEva()

		first, second := sut.Token(), sut.Token()

		Expect(first).To(HaveLen(43))
		Expect(second).NotTo(Equal(first))
		_, _, err := sut.LogIn(home, " EVA@acme.example", evasPassword)
		Expect(err).NotTo(HaveOccurred())
	})

	It("refuses a wrong password and an unknown email alike", func() {
		sut := forLoginsOfEva()

		user, _, err := sut.LogIn(home, "eva@acme.example", "wrong horse battery")
		Expect(err).To(MatchError(accounts.ErrLogin))
		Expect(user.Email).To(Equal("eva@acme.example"))
		for _, email := range []string{"jan@acme.example", "eva", ""} {
			user, _, err = sut.LogIn(home, email, evasPassword)
			Expect(err).To(MatchError(accounts.ErrLogin), email)
			Expect(user).To(BeZero(), email)
		}
	})

	It("refuses a user who has no password", func() {
		sut := forLoginsOfEva()
		_, err := sut.accounts.CreateUser(context.Background(), "jan@acme.example")
		Expect(err).NotTo(HaveOccurred())

		_, _, err = sut.LogIn(home, "jan@acme.example", "")

		Expect(err).To(MatchError(accounts.ErrLogin))
	})

	DescribeTable("stops after 10 wrong passwords for one email, from wherever they come, for 10 minutes",
		func(email string, after error) {
			sut := forLoginsOfEva()
			for i := range 10 {
				_, _, err := sut.LogIn(fmt.Sprintf("192.0.2.%d", i), email, "wrong horse battery")
				Expect(err).To(MatchError(accounts.ErrLogin))
			}

			_, _, err := sut.LogIn(home, email, evasPassword)
			Expect(err).To(MatchError(accounts.ErrTooManyLogins))
			sut.After(10 * time.Minute)
			_, _, err = sut.LogIn(home, email, evasPassword)
			Expect(errors.Is(err, after)).To(BeTrue())
		},
		Entry("a user's", "eva@acme.example", nil),
		Entry("nobody's", "nobody@acme.example", accounts.ErrLogin),
	)

	It("does not count the right passwords", func() {
		sut := forLoginsOfEva()

		for range 12 {
			sut.Token()
		}
	})

	DescribeTable("stops after 100 failed logins from one network address",
		func(from, sameNetwork, other string) {
			sut := forLoginsOfEva()
			for range 100 {
				_, _, err := sut.LogIn(from, "no email", "wrong horse battery")
				Expect(err).To(MatchError(accounts.ErrLogin))
			}

			_, _, err := sut.LogIn(sameNetwork, "eva@acme.example", evasPassword)
			Expect(err).To(MatchError(accounts.ErrTooManyLogins))
			_, _, err = sut.LogIn(other, "eva@acme.example", evasPassword)
			Expect(err).NotTo(HaveOccurred())
		},
		Entry("IPv4", "192.0.2.7", "::ffff:192.0.2.7", "192.0.2.8"),
		Entry("IPv6, where one computer has many", "2001:db8:0:1::7", "2001:db8:0:1:ffff::8", "2001:db8:0:2::7"),
	)

	It("does not lock an address out for an email that is locked", func() {
		sut := forLoginsOfEva()
		for range 10 {
			_, _, err := sut.LogIn("192.0.2.66", "eva@acme.example", "wrong horse battery")
			Expect(err).To(MatchError(accounts.ErrLogin))
		}

		for range 101 {
			_, _, err := sut.LogIn(home, "eva@acme.example", evasPassword)
			Expect(err).To(MatchError(accounts.ErrTooManyLogins))
		}

		_, _, err := sut.LogIn(home, "jan@acme.example", evasPassword)
		Expect(err).To(MatchError(accounts.ErrLogin))
		sut.store.down = "UncountLogin"
		_, _, err = sut.LogIn(home, "eva@acme.example", evasPassword)
		Expect(err).To(Equal(errDown))
	})

	It("forgets the failed logins of 10 minutes ago, though nobody logs in", func() {
		sut := forLoginsOfEva()
		_, _, err := sut.LogIn(home, "jan@acme.example", evasPassword)
		Expect(err).To(MatchError(accounts.ErrLogin))
		sut.After(10 * time.Minute)

		_, _, err = sut.LogIn("192.0.2.66", "eva", evasPassword)
		Expect(err).To(MatchError(accounts.ErrLogin))

		Expect(sut.store.LoginCounts()).To(Equal(1))
	})

	It("ends when the caller does not wait for its turn", func() {
		sut := forLoginsOfEva()
		gone, leave := context.WithCancel(context.Background())
		leave()

		Eventually(func() error {
			_, _, err := sut.accounts.LogIn(gone, netip.MustParseAddr(home), "eva@acme.example", evasPassword)
			return err
		}).Should(MatchError(context.Canceled))
		setup := forLogins()
		code := setup.SetupCode()
		Eventually(func() error {
			_, err := setup.accounts.SetUp(gone, code, "jan@acme.example", evasPassword)
			return err
		}).Should(MatchError(context.Canceled))
	})

	DescribeTable("tells when the store fails",
		func(call string) {
			sut := forLoginsOfEva()
			sut.store.down = call

			_, _, err := sut.LogIn(home, "eva@acme.example", evasPassword)

			Expect(err).To(MatchError(errDown))
		},
		Entry(nil, "CountLogin"), Entry(nil, "PasswordHash"), Entry(nil, "UncountLogin"),
		Entry(nil, "DeleteLoginCounts"), Entry(nil, "DeleteEndedSessions"), Entry(nil, "AddSession"),
	)

	It("tells when a stored hash is broken", func() {
		sut := forLoginsOfEva()
		sut.store.hash = "plain"

		_, _, err := sut.LogIn(home, "eva@acme.example", evasPassword)

		Expect(err).To(MatchError(ContainSubstring("cannot be read")))
	})
})

var _ = Describe("A session", func() {
	It("knows its user, and keeps its token for 10 minutes", func() {
		sut := forLoginsOfEva()
		token := sut.Token()

		session, newer, err := sut.Session(token)
		Expect(err).NotTo(HaveOccurred())
		Expect(session.User.Email).To(Equal("eva@acme.example"))
		Expect(newer).To(BeEmpty())
		sut.After(10*time.Minute - time.Second)
		Expect(sut.Newer(token)).To(BeEmpty())
	})

	It("is refused with a token nobody has", func() {
		_, _, err := forLoginsOfEva().Session("")
		Expect(err).To(MatchError(accounts.ErrNoSession))
	})

	It("gets another token after 10 minutes, and the old one works a minute longer", func() {
		sut := forLoginsOfEva()
		first := sut.Token()
		sut.After(10 * time.Minute)

		second := sut.Newer(first)

		Expect(second).NotTo(BeEmpty())
		Expect(sut.Newer(first)).To(BeEmpty())
		Expect(sut.Newer(second)).To(BeEmpty())
		sut.After(time.Minute)
		Expect(sut.Newer(first)).To(BeEmpty())
		sut.After(time.Second)
		_, _, err := sut.Session(first)
		Expect(err).To(MatchError(accounts.ErrNoSession))
	})

	It("ends for everybody when a replaced token comes back", func() {
		sut := forLoginsOfEva()
		stolen := sut.Token()
		sut.After(10 * time.Minute)
		second := sut.Newer(stolen)
		sut.After(5*time.Minute + time.Second)

		for _, token := range []string{stolen, second} {
			_, _, err := sut.Session(token)
			Expect(err).To(MatchError(accounts.ErrNoSession))
		}
	})

	It("does not go on with one token by never taking the new one", func() {
		sut := forLoginsOfEva()
		first := sut.Token()
		sut.After(10 * time.Minute)
		sut.Newer(first)
		for range 5 {
			sut.After(time.Minute)
			sut.Newer(first)
		}

		sut.After(time.Second)

		_, _, err := sut.Session(first)
		Expect(err).To(MatchError(accounts.ErrNoSession))
	})

	It("goes on when the browser never got the new token", func() {
		sut := forLoginsOfEva()
		first := sut.Token()
		sut.After(10 * time.Minute)
		lost := sut.Newer(first)
		sut.After(time.Minute + time.Second)

		third := sut.Newer(first)

		Expect(third).NotTo(BeEmpty())
		Expect(sut.Newer(third)).To(BeEmpty())
		_, _, err := sut.Session(lost)
		Expect(err).To(MatchError(accounts.ErrNoSession))
	})

	It("gives one new token to calls at the same time", func() {
		sut := forLoginsOfEva()
		first := sut.Token()
		sut.After(10 * time.Minute)
		var second string
		sut.store.beforeUpdate = func() { second = sut.Newer(first) }

		Expect(sut.Newer(first)).To(BeEmpty())

		Expect(sut.Newer(second)).To(BeEmpty())
	})

	It("ends for a call during which it is logged out", func() {
		sut := forLoginsOfEva()
		token := sut.Token()
		session, _, err := sut.Session(token)
		Expect(err).NotTo(HaveOccurred())
		sut.After(5 * time.Minute)
		sut.store.beforeUpdate = func() {
			Expect(sut.accounts.LogOut(context.Background(), session)).To(Succeed())
		}

		_, _, err = sut.Session(token)

		Expect(err).To(MatchError(accounts.ErrNoSession))
	})

	It("ends after 8 hours without use", func() {
		sut := forLoginsOfEva()
		token := sut.Token()
		sut.After(8*time.Hour - time.Second)
		token = sut.Newer(token)

		sut.After(8 * time.Hour)

		_, _, err := sut.Session(token)
		Expect(err).To(MatchError(accounts.ErrNoSession))
	})

	It("ends after 7 days of use", func() {
		sut := forLoginsOfEva()
		token := sut.Token()
		for range 7*24 - 1 {
			sut.After(time.Hour)
			token = sut.Newer(token)
		}

		sut.After(time.Hour)

		_, _, err := sut.Session(token)
		Expect(err).To(MatchError(accounts.ErrNoSession))
	})

	It("ends with a logout, and no other does", func() {
		sut := forLoginsOfEva()
		laptop, phone := sut.Token(), sut.Token()
		session, _, err := sut.Session(laptop)
		Expect(err).NotTo(HaveOccurred())

		Expect(sut.accounts.LogOut(context.Background(), session)).To(Succeed())

		_, _, err = sut.Session(laptop)
		Expect(err).To(MatchError(accounts.ErrNoSession))
		Expect(sut.Newer(phone)).To(BeEmpty())
	})

	It("tells when the store fails to end it", func() {
		sut := forLoginsOfEva()
		token := sut.Token()
		sut.After(10 * time.Minute)
		sut.Newer(token)
		sut.After(6 * time.Minute)
		sut.store.down = "DeleteSession"

		_, _, err := sut.Session(token)

		Expect(err).To(MatchError(errDown))
	})

	It("tells when the store fails", func() {
		sut := forLoginsOfEva()
		token := sut.Token()
		sut.After(5 * time.Minute)
		sut.store.down = "UpdateSession"

		_, _, err := sut.Session(token)

		Expect(err).To(MatchError(errDown))
	})
})

// loginsSUT is Accounts with a clock the test moves, over a store in memory
// that can fail.
type loginsSUT struct {
	accounts *accounts.Accounts
	store    *frailStore
	now      *time.Time
}

func forLogins() loginsSUT {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := &frailStore{Store: inmemory.New()}
	return loginsSUT{accounts.New(store, func() time.Time { return now }), store, &now}
}

// forLoginsOfEva has one user, the server admin Eva.
func forLoginsOfEva() loginsSUT {
	sut := forLogins()
	_, err := sut.SetUp(sut.SetupCode(), "eva@acme.example", evasPassword)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return sut
}

func (s loginsSUT) After(time time.Duration) { *s.now = s.now.Add(time) }

func (s loginsSUT) SetupCode() string {
	code, err := s.accounts.NewSetupCode(context.Background())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return code
}

func (s loginsSUT) SetUp(code, email, password string) (accounts.User, error) {
	return s.accounts.SetUp(context.Background(), code, email, password)
}

func (s loginsSUT) LogIn(from, email, password string) (accounts.User, string, error) {
	return s.accounts.LogIn(context.Background(), netip.MustParseAddr(from), email, password)
}

func (s loginsSUT) Session(token string) (accounts.Session, string, error) {
	return s.accounts.Session(context.Background(), token)
}

// Token logs Eva in and gives the session's token.
func (s loginsSUT) Token() string {
	_, token, err := s.LogIn(home, "eva@acme.example", evasPassword)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return token
}

// Newer uses a token that works, and gives the one that takes its place, if
// any.
func (s loginsSUT) Newer(token string) string {
	_, newer, err := s.Session(token)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return newer
}

// frailStore fails the one method named in down.
type frailStore struct {
	*inmemory.Store

	down string
	// hash is the password hash everybody has, when it is not empty.
	hash string
	// beforeUpdate runs once, just before a session is updated.
	beforeUpdate func()
}

func (s *frailStore) fails(method string) error {
	if s.down == method {
		return errDown
	}
	return nil
}

func (s *frailStore) PasswordHash(ctx context.Context, email string) (accounts.User, string, error) {
	user, hash, err := s.Store.PasswordHash(ctx, email)
	if s.hash != "" {
		hash = s.hash
	}
	return user, hash, errors.Join(err, s.fails("PasswordHash"))
}

func (s *frailStore) CountLogin(ctx context.Context, key accounts.Hash, now, windowStart time.Time) (int, error) {
	count, err := s.Store.CountLogin(ctx, key, now, windowStart)
	return count, errors.Join(err, s.fails("CountLogin"))
}

func (s *frailStore) UncountLogin(ctx context.Context, keys ...accounts.Hash) error {
	return cmp.Or(s.fails("UncountLogin"), s.Store.UncountLogin(ctx, keys...))
}

func (s *frailStore) DeleteLoginCounts(ctx context.Context, windowStart time.Time) error {
	return errors.Join(s.Store.DeleteLoginCounts(ctx, windowStart), s.fails("DeleteLoginCounts"))
}

func (s *frailStore) AddSession(ctx context.Context, session accounts.Session) error {
	return errors.Join(s.Store.AddSession(ctx, session), s.fails("AddSession"))
}

func (s *frailStore) UpdateSession(ctx context.Context, session accounts.Session, was accounts.Hash) (bool, error) {
	if before := s.beforeUpdate; before != nil {
		s.beforeUpdate = nil
		before()
	}
	written, err := s.Store.UpdateSession(ctx, session, was)
	return written, errors.Join(err, s.fails("UpdateSession"))
}

func (s *frailStore) DeleteSession(ctx context.Context, id uuid.UUID) error {
	return errors.Join(s.Store.DeleteSession(ctx, id), s.fails("DeleteSession"))
}

func (s *frailStore) DeleteEndedSessions(ctx context.Context, madeBy, usedBy time.Time) error {
	return errors.Join(s.Store.DeleteEndedSessions(ctx, madeBy, usedBy), s.fails("DeleteEndedSessions"))
}
