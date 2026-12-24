package accounts_test

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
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

var _ = Describe("The server admin", func() {
	It("can log in once they are made, and is the only one", func() {
		sut := forLogins()

		eva, err := sut.CreateServerAdmin("Eva@acme.example", evasPassword)

		Expect(err).NotTo(HaveOccurred())
		Expect(eva.ServerAdmin).To(BeTrue())
		Expect(eva.Email).To(Equal("eva@acme.example"))
		user, _, err := sut.LogIn(home, "eva@acme.example", evasPassword)
		Expect(err).NotTo(HaveOccurred())
		Expect(user).To(Equal(eva))
		_, err = sut.CreateServerAdmin("jan@acme.example", evasPassword)
		Expect(err).To(MatchError(accounts.ErrServerAdminExists))
	})

	It("is not made of an email that is none", func() {
		_, err := forLogins().CreateServerAdmin("eva", evasPassword)
		Expect(err).To(MatchError(accounts.ErrEmail))
	})

	DescribeTable("takes a password of 15 to 200 characters",
		func(password string, refusal error) {
			sut := forLogins()
			_, err := sut.CreateServerAdmin("eva@acme.example", password)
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

		Expect(first).To(HaveLen(130))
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
		Eventually(func() error {
			_, err := forLogins().accounts.CreateServerAdmin(gone, "eva@acme.example", evasPassword)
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
	It("knows its user for 10 minutes without the store", func() {
		sut := forLoginsOfEva()
		eva, token, err := sut.LogIn(home, "eva@acme.example", evasPassword)
		Expect(err).NotTo(HaveOccurred())
		sut.store.down = everything

		sut.After(10*time.Minute - time.Second)
		caller, newer, err := sut.Session(token)

		Expect(err).NotTo(HaveOccurred())
		Expect(caller).To(And(HaveField("User", eva.ID), HaveField("ServerAdmin", true)))
		Expect(newer).To(BeEmpty())
		sut.After(time.Second)
		_, _, err = sut.Session(token)
		Expect(err).To(MatchError(errDown))
	})

	It("does not make a server admin of another user", func() {
		sut := forLoginsOfEva()
		sut.CreateMember("jan@acme.example")

		caller, _, err := sut.Session(sut.TokenOf("jan@acme.example"))

		Expect(err).NotTo(HaveOccurred())
		Expect(caller.ServerAdmin).To(BeFalse())
	})

	It("refuses a token that is not ours, without the store", func() {
		sut := forLoginsOfEva()
		token := sut.Token()
		elsewhere := forLoginsOfEva().Token()
		sut.store.down = everything

		for _, other := range []string{"", "%", token[:100], token + "AAAA", elsewhere} {
			_, _, err := sut.Session(other)
			Expect(err).To(MatchError(accounts.ErrNoSession), other)
		}
		for i := range token {
			_, _, err := sut.Session(token[:i] + otherThan(token[i]) + token[i+1:])
			Expect(err).To(MatchError(accounts.ErrNoSession), "with another character at %d", i)
		}
	})

	It("gets another token after 10 minutes, and the old one works a minute longer", func() {
		sut := forLoginsOfEva()
		first := sut.Token()
		sut.After(10 * time.Minute)

		second := sut.Newer(first)

		Expect(second).NotTo(BeEmpty())
		Expect(sut.Newer(second)).To(BeEmpty())
		sut.After(time.Minute)
		Expect(sut.Newer(first)).To(BeEmpty())
		Expect(sut.Newer(second)).To(BeEmpty())
	})

	It("goes on when the browser never got the new token", func() {
		sut := forLoginsOfEva()
		first := sut.Token()
		sut.After(10 * time.Minute)
		sut.Newer(first)
		sut.After(time.Minute + time.Second)

		third := sut.Newer(first)

		Expect(third).NotTo(BeEmpty())
		sut.After(10 * time.Minute)
		Expect(sut.Newer(third)).NotTo(BeEmpty())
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

	DescribeTable("ends for everybody when two hold a token of it",
		func(thiefComes time.Duration) {
			sut := forLoginsOfEva()
			stolen := sut.Token()
			sut.After(10 * time.Minute)
			evas := sut.Newer(stolen)
			sut.After(thiefComes)
			// Within 5 minutes the thief gets a token too, and Eva's next one
			// tells.
			_, thiefs, _ := sut.Session(stolen)
			sut.After(10 * time.Minute)

			for _, token := range []string{evas, thiefs, stolen} {
				_, _, err := sut.Session(token)
				Expect(err).To(MatchError(accounts.ErrNoSession))
			}
		},
		Entry("the thief comes soon", 2*time.Minute),
		Entry("the thief comes late", 5*time.Minute+time.Second),
	)

	It("gives one new token to calls at the same time", func() {
		sut := forLoginsOfEva()
		first := sut.Token()
		sut.After(10 * time.Minute)
		var second string
		sut.store.beforeWrite = func() { second = sut.Newer(first) }

		Expect(sut.Newer(first)).To(BeEmpty())

		sut.After(10 * time.Minute)
		Expect(sut.Newer(second)).NotTo(BeEmpty())
	})

	It("ends for a call during which it is logged out", func() {
		sut := forLoginsOfEva()
		token := sut.Token()
		caller := sut.CallerOf(token)
		sut.After(10 * time.Minute)
		sut.store.beforeWrite = func() {
			Expect(sut.accounts.LogOut(context.Background(), caller)).To(Succeed())
		}

		_, _, err := sut.Session(token)

		Expect(err).To(MatchError(accounts.ErrNoSession))
	})

	It("ends after 8 hours without use, also when the key changed twice since", func() {
		sut := forLoginsOfEva()
		sut.After(11*time.Hour + 55*time.Minute)
		token := sut.Token()
		sut.After(10*time.Minute - time.Second)
		sut.CallerOf(token)
		sut.After(7*time.Hour + 50*time.Minute)
		token = sut.Newer(token)
		Expect(token).NotTo(BeEmpty())

		sut.After(8 * time.Hour)

		_, _, err := sut.Session(token)
		Expect(err).To(MatchError(accounts.ErrNoSession))
	})

	It("ends 7 days after the login, to the second", func() {
		sut := forLoginsOfEva()
		token := sut.Token()
		for range 7*24 - 1 {
			sut.After(time.Hour)
			token = sut.Newer(token)
		}
		sut.After(55 * time.Minute)
		token = sut.Newer(token)
		sut.After(5*time.Minute - time.Second)
		sut.CallerOf(token)

		sut.After(time.Second)

		_, _, err := sut.Session(token)
		Expect(err).To(MatchError(accounts.ErrNoSession))
	})

	It("ends with a logout within 10 minutes, and no other does", func() {
		sut := forLoginsOfEva()
		laptop, phone := sut.Token(), sut.Token()

		Expect(sut.accounts.LogOut(context.Background(), sut.CallerOf(laptop))).To(Succeed())

		sut.After(10 * time.Minute)
		_, _, err := sut.Session(laptop)
		Expect(err).To(MatchError(accounts.ErrNoSession))
		Expect(sut.Newer(phone)).NotTo(BeEmpty())
	})

	DescribeTable("tells when the store fails",
		func(call string, later time.Duration) {
			sut := forLoginsOfEva()
			token := sut.Token()
			sut.After(10 * time.Minute)
			if later > 0 {
				sut.Newer(token)
				sut.After(later)
			}
			sut.store.down = call

			_, _, err := sut.Session(token)

			Expect(err).To(MatchError(errDown))
		},
		Entry("to find it", "Session", time.Duration(0)),
		Entry("to renew it", "UpdateSession", time.Duration(0)),
		Entry("to end it", "DeleteSession", 6*time.Minute),
	)
})

var _ = Describe("The keys that sign sessions", func() {
	It("change at noon and at midnight, are known 10 minutes before, and let nobody in 30 minutes after", func() {
		sut := forLoginsOfEva()
		sut.Token()
		Expect(sut.KeyTurns()).To(HaveExactElements(noon()))

		sut.After(12*time.Hour - 10*time.Minute)
		sut.Token()

		Expect(sut.KeyTurns()).To(HaveExactElements(noon(), noon().Add(12*time.Hour)))
		old := sut.Token()
		sut.After(10*time.Minute - time.Second)
		sut.CallerOf(old)
		sut.After(time.Second)
		sut.Token()
		_, _, err := sut.Session(sut.MadeWithKeyOf(noon()))
		Expect(err).NotTo(HaveOccurred())
		sut.After(30 * time.Minute)
		_, _, err = sut.Session(sut.MadeWithKeyOf(noon()))
		Expect(err).To(MatchError(accounts.ErrNoSession))
	})

	It("are deleted 9 hours after their turn", func() {
		sut := forLoginsOfEva()
		sut.Token()
		sut.After(24 * time.Hour)
		sut.Token()

		Expect(sut.KeyTurns()).To(HaveExactElements(noon().Add(24 * time.Hour)))
	})

	It("are the same at another control plane, also one whose clock is behind", func() {
		sut := forLoginsOfEva()
		other := sut.AnotherControlPlane()
		sut.After(11*time.Hour + 55*time.Minute)
		other.After(11*time.Hour + 55*time.Minute)
		sut.CallerOf(other.Token())
		other.CallerOf(sut.Token())

		sut.After(5 * time.Minute)

		other.store.down = everything
		other.CallerOf(sut.Token())
	})

	DescribeTable("let nobody in while they cannot be read, and are asked for every 10 seconds",
		func(call string) {
			sut := forLoginsOfEva()
			token := sut.AnotherControlPlane().Token()
			sut.store.down = call
			_, _, err := sut.Session(token)
			Expect(err).To(MatchError(errDown))
			sut.store.down = ""

			sut.After(10*time.Second - time.Microsecond)
			_, _, err = sut.Session(token)
			Expect(err).To(MatchError(errDown))
			_, _, err = sut.LogIn(home, "eva@acme.example", evasPassword)
			Expect(err).To(MatchError(errDown))
			sut.After(time.Microsecond)
			sut.CallerOf(token)
		},
		Entry(nil, "SessionKeys"), Entry(nil, "AddSessionKey"),
	)

	It("let users in when the old ones cannot be deleted", func() {
		sut := forLoginsOfEva()
		sut.store.down = "DeleteSessionKeys"

		sut.CallerOf(sut.Token())
	})

	It("let users in while another call looks for the next one", func() {
		sut := forLoginsOfEva()
		sut.After(11*time.Hour + 45*time.Minute)
		token := sut.Token()
		sut.After(5 * time.Minute)
		letIn := false
		sut.store.beforeKey = func() {
			sut.CallerOf(token)
			letIn = true
		}

		sut.CallerOf(token)

		Expect(letIn).To(BeTrue())
	})

	It("are read once for calls at the same time", func() {
		sut := forLoginsOfEva()
		token := sut.AnotherControlPlane().Token()
		reads := 0
		sut.store.beforeKeys = func() { reads++ }

		var calls sync.WaitGroup
		for range 20 {
			calls.Go(func() {
				defer GinkgoRecover()
				sut.CallerOf(token)
			})
		}
		calls.Wait()

		Expect(reads).To(Equal(1))
	})

	It("go on when the next one cannot be stored yet", func() {
		sut := forLoginsOfEva()
		sut.Token()
		sut.After(11*time.Hour + 50*time.Minute)
		sut.store.down = "AddSessionKey"

		sut.CallerOf(sut.Token())
	})

	It("are read for everybody, also when the first who needs them leaves", func() {
		sut := forLoginsOfEva()
		token := sut.AnotherControlPlane().Token()
		gone, leave := context.WithCancel(context.Background())
		leave()

		_, _, err := sut.accounts.Caller(gone, token)

		Expect(err).NotTo(HaveOccurred())
	})
})

// everything is what is down when the whole store is.
const everything = "everything"

func noon() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) }

// otherThan is a character of a token other than this one, whose bits all
// count.
func otherThan(character byte) string {
	if character == 'A' {
		return "Q"
	}
	return "A"
}

// loginsSUT is Accounts with a clock the test moves, over a store in memory
// that can fail.
type loginsSUT struct {
	accounts *accounts.Accounts
	store    *frailStore
	now      *time.Time
}

func forLogins() loginsSUT {
	now := noon()
	store := &frailStore{Store: inmemory.New()}
	return loginsSUT{accounts.New(store, func() time.Time { return now }), store, &now}
}

// forLoginsOfEva has one user, the server admin Eva.
func forLoginsOfEva() loginsSUT {
	sut := forLogins()
	_, err := sut.CreateServerAdmin("eva@acme.example", evasPassword)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return sut
}

func (s loginsSUT) After(time time.Duration) { *s.now = s.now.Add(time) }

func (s loginsSUT) CreateServerAdmin(email, password string) (accounts.User, error) {
	return s.accounts.CreateServerAdmin(context.Background(), email, password)
}

func (s loginsSUT) LogIn(from, email, password string) (accounts.User, string, error) {
	return s.accounts.LogIn(context.Background(), netip.MustParseAddr(from), email, password)
}

// AnotherControlPlane is one with the same users and a clock of its own.
func (s loginsSUT) AnotherControlPlane() loginsSUT {
	now := *s.now
	store := &frailStore{Store: s.store.Store}
	return loginsSUT{accounts.New(store, func() time.Time { return now }), store, &now}
}

// CreateMember makes a user of the first admin of a new organization.
func (s loginsSUT) CreateMember(email string) {
	acme, err := s.accounts.CreateOrganization(context.Background(), "Acme")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	eva, err := s.accounts.UserByEmail(context.Background(), "eva@acme.example")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	_, token, err := s.accounts.InviteFirstAdmin(context.Background(), eva.ID, acme.ID, email)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	_, _, err = s.accounts.AcceptInvitation(context.Background(), netip.MustParseAddr(home), token, evasPassword)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
}

// KeyTurns are when the turns of the stored keys begin, the first one first.
func (s loginsSUT) KeyTurns() []time.Time {
	keys, err := s.store.SessionKeys(context.Background())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	var turns []time.Time
	for _, key := range keys {
		turns = append(turns, key.From)
	}
	slices.SortFunc(turns, time.Time.Compare)
	return turns
}

// MadeWithKeyOf is a token that whoever stole the key of a turn makes, for a
// session that does not exist, to last 10 minutes from now.
func (s loginsSUT) MadeWithKeyOf(turn time.Time) string {
	keys, err := s.store.SessionKeys(context.Background())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	key := keys[slices.IndexFunc(keys, func(key accounts.SessionKey) bool { return key.From.Equal(turn) })]
	token, err := binary.Append(nil, binary.BigEndian, []int64{turn.Unix(), s.now.Add(10 * time.Minute).UnixMicro(), 0, 0, 0, 0})
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	// Whether they are the server admin, and their only organization.
	token = append(token, make([]byte, 17)...)
	mac := hmac.New(sha256.New, key.Key[:])
	mac.Write(token)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(token))
}

func (s loginsSUT) Session(token string) (accounts.Caller, string, error) {
	return s.accounts.Caller(context.Background(), token)
}

// Token logs Eva in and gives the session's token.
func (s loginsSUT) Token() string { return s.TokenOf("eva@acme.example") }

func (s loginsSUT) TokenOf(email string) string {
	_, token, err := s.LogIn(home, email, evasPassword)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	return token
}

// CallerOf uses a token that lets in.
func (s loginsSUT) CallerOf(token string) accounts.Caller {
	caller, _, err := s.Session(token)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return caller
}

// Newer uses a token that works, and gives the one that takes its place, if
// any.
func (s loginsSUT) Newer(token string) string {
	_, newer, err := s.Session(token)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return newer
}

// frailStore fails the one method named in down, or everything.
type frailStore struct {
	*inmemory.Store

	down string
	// hash is the password hash everybody has, when it is not empty.
	hash string
	// beforeWrite runs once, just before a session is added or updated, or an
	// invitation is accepted.
	beforeWrite func()
	// beforeKey runs once, just before a key is added, and beforeKeys each
	// time before they are read.
	beforeKey, beforeKeys func()
}

func (s *frailStore) fails(method string) error {
	if s.down == method || s.down == everything {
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

func (s *frailStore) runBefore() {
	if before := s.beforeWrite; before != nil {
		s.beforeWrite = nil
		before()
	}
}

func (s *frailStore) AddSession(ctx context.Context, session accounts.Session, passwordHash string) error {
	s.runBefore()
	return errors.Join(s.Store.AddSession(ctx, session, passwordHash), s.fails("AddSession"))
}

func (s *frailStore) Session(ctx context.Context, id uuid.UUID) (accounts.Session, error) {
	session, err := s.Store.Session(ctx, id)
	return session, errors.Join(s.fails("Session"), err)
}

func (s *frailStore) SessionKeys(ctx context.Context) ([]accounts.SessionKey, error) {
	if s.beforeKeys != nil {
		s.beforeKeys()
	}
	keys, err := s.Store.SessionKeys(ctx)
	return keys, errors.Join(err, ctx.Err(), s.fails("SessionKeys"))
}

func (s *frailStore) AddSessionKey(ctx context.Context, key accounts.SessionKey) error {
	if before := s.beforeKey; before != nil {
		s.beforeKey = nil
		before()
	}
	return cmp.Or(s.fails("AddSessionKey"), s.Store.AddSessionKey(ctx, key))
}

func (s *frailStore) DeleteSessionKeys(ctx context.Context, before time.Time) error {
	return cmp.Or(s.fails("DeleteSessionKeys"), s.Store.DeleteSessionKeys(ctx, before))
}

func (s *frailStore) UpdateSession(ctx context.Context, session accounts.Session, was accounts.Hash) (bool, error) {
	s.runBefore()
	written, err := s.Store.UpdateSession(ctx, session, was)
	return written, errors.Join(err, s.fails("UpdateSession"))
}

func (s *frailStore) DeleteSession(ctx context.Context, id uuid.UUID) error {
	return errors.Join(s.Store.DeleteSession(ctx, id), s.fails("DeleteSession"))
}

func (s *frailStore) DeleteEndedSessions(ctx context.Context, madeBy, usedBy time.Time) error {
	return errors.Join(s.Store.DeleteEndedSessions(ctx, madeBy, usedBy), s.fails("DeleteEndedSessions"))
}
