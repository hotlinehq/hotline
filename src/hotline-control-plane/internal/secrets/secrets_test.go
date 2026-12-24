package secrets_test

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/secrets"
)

var _ = Describe("The secrets of an organization", func() {
	It("are given back as they were saved", func() {
		sut := forAcme(keyOf("a"))

		sut.HasSaved("login", "from Microsoft")
		sut.HasSaved("other", "for something else")

		Expect(sut.Get("login")).To(Equal("from Microsoft"))
		Expect(sut.Get("other")).To(Equal("for something else"))
	})

	It("are not readable in the store, which knows who saved them and when", func() {
		sut := forAcme(keyOf("a"))

		sut.HasSaved("login", "from Microsoft")

		kept := sut.Kept("login")
		Expect(string(kept.Encrypted)).NotTo(ContainSubstring("Microsoft"))
		Expect(kept.SavedBy).To(Equal(sut.eva))
		Expect(kept.SavedAt).To(Equal(noon()))
	})

	It("look different each time, so nobody sees that two are the same", func() {
		sut := forAcme(keyOf("a"))

		sut.HasSaved("login", "from Microsoft")
		first := sut.Kept("login")
		sut.HasSaved("login", "from Microsoft")

		Expect(sut.Kept("login").Encrypted).NotTo(Equal(first.Encrypted))
	})

	It("are replaced by a new one, and gone once deleted", func() {
		sut := forAcme(keyOf("a"))
		sut.HasSaved("login", "old")

		sut.HasSaved("login", "new")
		Expect(sut.Get("login")).To(Equal("new"))
		Expect(sut.Delete(context.Background(), sut.eva, sut.acme, "login")).To(Succeed())

		_, err := sut.Get("login")
		Expect(err).To(MatchError(secrets.ErrNotFound))
	})

	DescribeTable("cannot be read when somebody changed the store",
		func(change func(sut secretsSUT)) {
			sut := forAcme(keyOf("a"))
			sut.HasSaved("login", "from Microsoft")
			sut.HasSaved("other", "for something else")

			change(sut)

			_, err := sut.Get("login")
			Expect(err).To(MatchError(secrets.ErrUnreadable))
		},
		Entry("and moved one to another name", func(sut secretsSUT) { sut.Overwrite("login", sut.Kept("other").Encrypted) }),
		Entry("and took one of another organization", func(sut secretsSUT) { sut.Overwrite("login", sut.OfAnotherOrganization("login")) }),
		Entry("and cut one off", func(sut secretsSUT) { sut.Overwrite("login", []byte("short")) }),
	)

	It("are neither saved nor read without a key, but can be deleted", func() {
		sut := forAcme(keyOf("a"))
		sut.HasSaved("login", "from Microsoft")

		Expect(sut.HasKey()).To(BeTrue())
		sut.StartsAgainWith()

		Expect(sut.HasKey()).To(BeFalse())
		Expect(sut.Save(context.Background(), sut.eva, sut.acme, "login", "new")).To(MatchError(secrets.ErrNoKey))
		_, err := sut.Get("login")
		Expect(err).To(MatchError(secrets.ErrNoKey))
		Expect(sut.Delete(context.Background(), sut.eva, sut.acme, "login")).To(Succeed())
	})

	It("are not readable with another key", func() {
		sut := forAcme(keyOf("a"))
		sut.HasSaved("login", "from Microsoft")

		sut.StartsAgainWith(keyOf("b"))

		_, err := sut.Get("login")
		Expect(err).To(MatchError(secrets.ErrUnreadable))
	})

	It("tell when the store fails", func() {
		sut := forAcme(keyOf("a"))
		sut.HasSaved("login", "from Microsoft")

		sut.store.failure = errDown

		_, err := sut.Get("login")
		Expect(err).To(MatchError(errDown))
		_, err = sut.ChangeKey(context.Background())
		Expect(err).To(MatchError(errDown))
	})

	Context("when the key changes", func() {
		It("stay readable all the time, and need the new key alone at the end", func() {
			sut := forAcme(keyOf("old"))
			sut.HasSaved("login", "from Microsoft")
			sut.HasSaved("other", "for something else")

			sut.StartsAgainWith(keyOf("new"), keyOf("old"))
			Expect(sut.Get("login")).To(Equal("from Microsoft"))
			sut.HasSaved("other", "saved with the new key")
			Expect(sut.ChangeKey(context.Background())).To(Equal(1))
			Expect(sut.ChangeKey(context.Background())).To(BeZero())
			sut.StartsAgainWith(keyOf("new"))

			Expect(sut.Get("login")).To(Equal("from Microsoft"))
			Expect(sut.Get("other")).To(Equal("saved with the new key"))
		})

		It("still say who saved them and when", func() {
			sut := forAcme(keyOf("old"))
			sut.HasSaved("login", "from Microsoft")
			before := sut.Kept("login")

			sut.StartsAgainWith(keyOf("new"), keyOf("old"))
			Expect(sut.ChangeKey(context.Background())).To(Equal(1))

			after := sut.Kept("login")
			Expect(after.Encrypted).NotTo(Equal(before.Encrypted))
			after.Encrypted = before.Encrypted
			Expect(after).To(Equal(before))
		})

		It("are all changed but the one that neither key reads, which is named", func() {
			sut := forAcme(keyOf("old"))
			sut.HasSaved("a broken one", "from Microsoft")
			sut.HasSaved("login", "from Microsoft")
			sut.Overwrite("a broken one", []byte("something else entirely, of some length"))

			sut.StartsAgainWith(keyOf("new"), keyOf("old"))
			changed, err := sut.ChangeKey(context.Background())

			Expect(changed).To(Equal(1))
			Expect(err).To(MatchError(secrets.ErrUnreadable))
			Expect(err).To(MatchError(And(ContainSubstring("a broken one"), ContainSubstring(sut.acme.String()))))
			sut.StartsAgainWith(keyOf("new"))
			Expect(sut.Get("login")).To(Equal("from Microsoft"))
		})

		It("are not counted when somebody saves them at the same moment", func() {
			sut := forAcme(keyOf("old"))
			sut.HasSaved("login", "from Microsoft")
			sut.StartsAgainWith(keyOf("new"), keyOf("old"))

			sut.store.beforeReplace = func() { sut.HasSaved("login", "newer") }

			Expect(sut.ChangeKey(context.Background())).To(BeZero())
			Expect(sut.Get("login")).To(Equal("newer"))
		})

		It("are left alone once the store takes no change, as the next would fail too", func() {
			sut := forAcme(keyOf("old"))
			sut.HasSaved("login", "from Microsoft")
			sut.HasSaved("other", "for something else")
			sut.StartsAgainWith(keyOf("new"), keyOf("old"))

			sut.store.replaceFailure = errDown
			changed, err := sut.ChangeKey(context.Background())

			Expect(changed).To(BeZero())
			Expect(err).To(MatchError(errDown))
			Expect(sut.store.replaced).To(Equal(1))
		})

		It("are not changed without a key", func() {
			sut := forAcme()

			_, err := sut.ChangeKey(context.Background())

			Expect(err).To(MatchError(secrets.ErrNoKey))
		})
	})
})

var _ = Describe("A key", func() {
	DescribeTable("is refused, and not repeated, when it is not 32 random bytes in base64",
		func(text string) {
			_, err := secrets.ParseKey(text)

			Expect(err).To(MatchError(secrets.ErrKey))
			Expect(err).NotTo(MatchError(ContainSubstring("s3cret")))
		},
		Entry("but nothing", ""),
		Entry("but a password", "s3cret"),
		Entry("but 16 bytes", base64.StdEncoding.EncodeToString(make([]byte, 16))),
		Entry("but 33 bytes", base64.StdEncoding.EncodeToString(make([]byte, 33))),
	)
})

func noon() time.Time { return time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC) }

// keyOf makes a key that is the same for the same name.
func keyOf(name string) secrets.Key {
	key, err := secrets.ParseKey(base64.StdEncoding.EncodeToString([]byte((name + strings.Repeat(".", 32))[:32])))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return key
}

var errDown = errors.New("the store is down")

// frailStore fails once it is told to.
type frailStore struct {
	*inmemory.Store

	failure, replaceFailure error
	// beforeReplace is what others do between the read and the change.
	beforeReplace func()
	replaced      int
}

func (s *frailStore) Secret(ctx context.Context, organization uuid.UUID, name string) (secrets.Secret, error) {
	if s.failure != nil {
		return secrets.Secret{}, s.failure
	}
	return s.Store.Secret(ctx, organization, name)
}

func (s *frailStore) Secrets(ctx context.Context) ([]secrets.Secret, error) {
	if s.failure != nil {
		return nil, s.failure
	}
	return s.Store.Secrets(ctx)
}

func (s *frailStore) ReplaceEncrypted(ctx context.Context, secret secrets.Secret, encrypted []byte) (bool, error) {
	s.replaced++
	if s.replaceFailure != nil {
		return false, s.replaceFailure
	}
	if s.beforeReplace != nil {
		s.beforeReplace()
	}
	return s.Store.ReplaceEncrypted(ctx, secret, encrypted)
}

// secretsSUT is the secrets of Acme, whose admin is Eva.
type secretsSUT struct {
	*secrets.Secrets

	store     *frailStore
	users     *accounts.Accounts
	acme, eva uuid.UUID
}

func forAcme(keys ...secrets.Key) secretsSUT {
	ctx, store := context.Background(), &frailStore{Store: inmemory.New()}
	users := accounts.New(store, noon)
	eva, err := users.CreateServerAdmin(ctx, "eva@acme.example", "correct horse battery")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	sut := secretsSUT{secrets.New(store, noon, keys...), store, users, uuid.Nil(), eva.ID}
	sut.acme = sut.organization("Acme")
	return sut
}

// organization makes one whose admin is Eva.
func (s secretsSUT) organization(name string) uuid.UUID {
	organization, err := s.users.CreateOrganization(context.Background(), name)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	Expect(s.users.AddMember(context.Background(), organization.ID, s.eva, accounts.Admin)).WithOffset(2).To(Succeed())
	return organization.ID
}

// StartsAgainWith is a new start of the control plane, with other keys.
func (s *secretsSUT) StartsAgainWith(keys ...secrets.Key) {
	s.Secrets = secrets.New(s.store, noon, keys...)
}

func (s secretsSUT) HasSaved(name, secret string) {
	Expect(s.Save(context.Background(), s.eva, s.acme, name, secret)).WithOffset(1).To(Succeed())
}

func (s secretsSUT) Get(name string) (string, error) {
	return s.Read(context.Background(), s.acme, name)
}

// Kept is what the store has.
func (s secretsSUT) Kept(name string) secrets.Secret {
	kept, err := s.store.Secret(context.Background(), s.acme, name)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return kept
}

// Overwrite changes the store past the control plane.
func (s secretsSUT) Overwrite(name string, encrypted []byte) {
	Expect(s.store.ReplaceEncrypted(context.Background(), s.Kept(name), encrypted)).WithOffset(1).To(BeTrue())
}

// OfAnotherOrganization is what the store has of a secret with the same name.
func (s secretsSUT) OfAnotherOrganization(name string) []byte {
	other := s
	other.acme = s.organization("Bolt")
	other.HasSaved(name, "of Bolt")
	return other.Kept(name).Encrypted
}
