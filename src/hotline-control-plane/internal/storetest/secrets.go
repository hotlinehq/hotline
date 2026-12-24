package storetest

import (
	"context"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/secrets"
)

// AccountsAndSecrets is one store of both.
type AccountsAndSecrets interface {
	accounts.Store
	secrets.Store
}

// KeepsSecrets are the tests of what every secrets.Store does.
func KeepsSecrets(empty func() AccountsAndSecrets) {
	It("gives each organization its own secrets", func() {
		sut := forSecrets(empty())
		acme, eva := sut.Company("Acme")
		bolt, jan := sut.Company("Bolt")
		first, second, third := sut.Secret(acme, eva, "login", "a"), sut.Secret(acme, eva, "other", "b"), sut.Secret(bolt, jan, "login", "c")

		Expect(sut.Find(acme, "login")).To(Equal(first))
		Expect(sut.Find(acme, "other")).To(Equal(second))
		Expect(sut.Find(bolt, "login")).To(Equal(third))
		_, err := sut.Find(bolt, "other")
		Expect(err).To(MatchError(secrets.ErrNotFound))
		Expect(sut.secrets.Secrets(context.Background())).To(ConsistOf(first, second, third))
	})

	It("keeps the secret that was saved last under a name", func() {
		sut := forSecrets(empty())
		acme, eva := sut.Company("Acme")
		sut.Secret(acme, eva, "login", "old")
		jan := sut.User("jan@acme.example")
		sut.Join(acme, jan, accounts.Admin)

		later := newSecret(acme, jan, "login", "new")
		later.SavedAt = noon().Add(time.Hour)
		Expect(sut.secrets.SaveSecret(context.Background(), later)).To(Succeed())

		Expect(sut.secrets.Secrets(context.Background())).To(Equal([]secrets.Secret{later}))
	})

	It("deletes a secret of the organization alone", func() {
		sut := forSecrets(empty())
		acme, eva := sut.Company("Acme")
		bolt, jan := sut.Company("Bolt")
		sut.Secret(acme, eva, "login", "a")
		other := sut.Secret(bolt, jan, "login", "b")

		Expect(sut.secrets.DeleteSecret(context.Background(), eva.ID, acme.ID, "login")).To(Succeed())
		Expect(sut.secrets.DeleteSecret(context.Background(), eva.ID, acme.ID, "login")).To(MatchError(secrets.ErrNotFound))

		Expect(sut.secrets.Secrets(context.Background())).To(Equal([]secrets.Secret{other}))
	})

	It("takes a change of secrets from the organization's own admin alone", func() {
		sut := forSecrets(empty())
		acme, eva := sut.Company("Acme")
		_, jan := sut.Company("Bolt")
		viewer := sut.User("zoe@acme.example")
		sut.Join(acme, viewer, accounts.Viewer)
		kept := sut.Secret(acme, eva, "login", "a")

		for by, why := range map[uuid.UUID]error{viewer.ID: accounts.ErrNotAdmin, jan.ID: accounts.ErrNotFound} {
			Expect(sut.secrets.SaveSecret(context.Background(), newSecret(acme, accounts.User{ID: by}, "login", "b"))).To(MatchError(why))
			Expect(sut.secrets.DeleteSecret(context.Background(), by, acme.ID, "login")).To(MatchError(why))
		}

		Expect(sut.Find(acme, "login")).To(Equal(kept))
	})

	It("replaces what is encrypted, unless the secret changed since it was read", func() {
		sut := forSecrets(empty())
		acme, eva := sut.Company("Acme")
		read, other := sut.Secret(acme, eva, "login", "old key"), sut.Secret(acme, eva, "other", "old key")

		Expect(sut.secrets.ReplaceEncrypted(context.Background(), read, []byte("new key"))).To(Succeed())
		Expect(sut.secrets.ReplaceEncrypted(context.Background(), read, []byte("too late"))).To(Succeed())
		Expect(sut.secrets.ReplaceEncrypted(context.Background(), newSecret(acme, eva, "gone", "a"), []byte("b"))).To(Succeed())

		read.Encrypted = []byte("new key")
		Expect(sut.secrets.Secrets(context.Background())).To(ConsistOf(read, other))
	})
}

type secretsSUT struct {
	storeSUT

	secrets secrets.Store
}

func forSecrets(store AccountsAndSecrets) secretsSUT { return secretsSUT{forStore(store), store} }

func newSecret(of accounts.Organization, by accounts.User, name, encrypted string) secrets.Secret {
	return secrets.Secret{Organization: of.ID, Name: name, Encrypted: []byte(encrypted), SavedBy: by.ID, SavedAt: noon()}
}

// Secret stores one the test only needs to be there.
func (s secretsSUT) Secret(of accounts.Organization, by accounts.User, name, encrypted string) secrets.Secret {
	secret := newSecret(of, by, name, encrypted)
	Expect(s.secrets.SaveSecret(context.Background(), secret)).WithOffset(1).To(Succeed())
	return secret
}

func (s secretsSUT) Find(of accounts.Organization, name string) (secrets.Secret, error) {
	return s.secrets.Secret(context.Background(), of.ID, name)
}
