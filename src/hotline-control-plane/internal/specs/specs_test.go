package specs_test

import (
	"context"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/specs"
)

var _ = Describe("A version of a spec", func() {
	It("waits for a file, which its link takes for 15 minutes", func() {
		sut := forAcme()

		first, err := sut.Create(context.Background(), sut.eva, sut.acme, "stripe")
		Expect(err).NotTo(HaveOccurred())
		Expect(first.Version).To(And(HaveField("Number", 1), HaveField("State", specs.Waiting), HaveField("CreatedAt", sut.now)))
		Expect(first.Version.ID.String()[14]).To(BeEquivalentTo('7'), "a UUID of version 7")
		Expect(first.Version.Spec.String()[14]).To(BeEquivalentTo('7'), "a UUID of version 7")
		Expect(first.Token).To(MatchRegexp(`^[\w-]{43}$`))
		Expect(first.EndsAt).To(Equal(sut.now.Add(15 * time.Minute)))
		_, err = sut.File(context.Background(), sut.acme, first.Version.ID)
		Expect(err).To(MatchError(specs.ErrNoFile))

		Expect(sut.UploadOrganization(context.Background(), first.Token)).To(Equal(sut.acme))
		Expect(sut.StoreFile(context.Background(), first.Token, []byte("one"))).To(Succeed())
		sut.now = first.EndsAt
		Expect(sut.StoreFile(context.Background(), first.Token, []byte("two"))).To(MatchError(specs.ErrNoUpload))

		Expect(sut.File(context.Background(), sut.acme, first.Version.ID)).To(BeEquivalentTo("one"))
	})

	It("has a link of its own each time it is started", func() {
		sut := forAcme()
		first := sut.Spec("stripe")

		second, err := sut.Start(context.Background(), sut.eva, sut.acme, first.Version.Spec)

		Expect(err).NotTo(HaveOccurred())
		Expect(second.Version).To(Equal(first.Version))
		Expect(sut.StoreFile(context.Background(), first.Token, []byte("one"))).To(MatchError(specs.ErrNoUpload))
		Expect(sut.StoreFile(context.Background(), second.Token, []byte("two"))).To(Succeed())
	})

	It("is not started or checked by who is no admin", func() {
		sut := forAcme()
		version := sut.Spec("stripe").Version

		upload, err := sut.Create(context.Background(), uuid.NewV7(), sut.acme, "s3")
		Expect(err).To(MatchError(accounts.ErrNotFound))
		Expect(upload).To(BeZero())
		upload, err = sut.Start(context.Background(), uuid.NewV7(), sut.acme, version.Spec)
		Expect(err).To(MatchError(accounts.ErrNotFound))
		Expect(upload).To(BeZero())
		_, err = sut.StartCheck(context.Background(), uuid.NewV7(), sut.acme, version.ID)
		Expect(err).To(MatchError(accounts.ErrNotFound))
	})

	It("is listed, and not found when nobody started it", func() {
		sut := forAcme()
		version := sut.Spec("stripe").Version

		Expect(sut.Version(context.Background(), sut.acme, version.ID)).To(Equal(version))
		Expect(sut.List(context.Background(), sut.acme)).To(Equal([]specs.Version{version}))
		Expect(sut.Versions(context.Background(), sut.acme, version.Spec)).To(Equal([]specs.Version{version}))
		_, err := sut.Versions(context.Background(), sut.acme, uuid.NewV7())
		Expect(err).To(MatchError(specs.ErrNotFound))
	})
})

// specsSUT are the specs of Acme, whose admin is Eva.
type specsSUT struct {
	*specs.Specs

	acme, eva uuid.UUID
	now       time.Time
}

func forAcme() *specsSUT {
	return forAcmeWith(inmemory.New(), func([]byte) (specs.Result, error) { return specs.Result{}, nil })
}

// store is one store of accounts and specs.
type store interface {
	accounts.Store
	specs.Store
}

func forAcmeWith(store store, check func([]byte) (specs.Result, error)) *specsSUT {
	s := &specsSUT{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	clock := func() time.Time { return s.now }
	users := accounts.New(store, clock)
	acme, err := users.CreateOrganization(context.Background(), "Acme")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	eva, err := users.CreateUser(context.Background(), "eva@acme.example")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(users.AddMember(context.Background(), acme.ID, eva.ID, accounts.Admin)).WithOffset(1).To(Succeed())
	s.acme, s.eva = acme.ID, eva.ID
	s.Specs = specs.New(store, clock, check)
	return s
}

// Spec makes a spec.
func (s *specsSUT) Spec(name string) specs.Upload {
	upload, err := s.Create(context.Background(), s.eva, s.acme, name)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return upload
}
