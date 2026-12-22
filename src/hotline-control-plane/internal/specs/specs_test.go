package specs_test

import (
	"context"
	"errors"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/specs"
)

var _ = Describe("A spec", func() {
	It("gets a new version with each new document", func() {
		sut := forAcme()

		first, isNew, err := sut.Save("stripe", "one")
		Expect(err).NotTo(HaveOccurred())
		Expect(isNew).To(BeTrue())
		second, _, err := sut.Save("stripe", "two")
		Expect(err).NotTo(HaveOccurred())

		Expect(first).To(Equal(specs.Version{Organization: sut.acme, Spec: "stripe", Number: 1, Size: 3, CreatedAt: sut.now}))
		Expect(sut.List(context.Background(), sut.acme)).To(Equal([]specs.Version{second}))
		Expect(sut.Versions(context.Background(), sut.acme, "stripe")).To(Equal([]specs.Version{second, first}))
		Expect(sut.Document(context.Background(), sut.acme, "stripe", 1)).To(BeEquivalentTo("one"))
	})

	It("is not found when nobody saved it", func() {
		sut := forAcme()

		_, err := sut.Versions(context.Background(), sut.acme, "stripe")

		Expect(err).To(MatchError(specs.ErrNotFound))
	})

	It("is not saved when the proxies cannot use it, and tells every problem", func() {
		sut := forAcme()
		sut.FindProblems("no openapi line", "a $ref points nowhere")

		_, _, err := sut.Save("stripe", "one")

		Expect(err).To(And(BeAssignableToTypeOf(&specs.InvalidError{}), HaveField("Problems", []string{"no openapi line", "a $ref points nowhere"}),
			MatchError("the spec cannot be used: no openapi line; a $ref points nowhere")))
		Expect(sut.List(context.Background(), sut.acme)).To(BeEmpty())
	})

	It("is not saved when it could not be checked", func() {
		sut := forAcme()
		sut.checked = errNoProcess

		_, _, err := sut.Save("stripe", "one")

		Expect(err).To(MatchError(errNoProcess))
		Expect(sut.List(context.Background(), sut.acme)).To(BeEmpty())
	})

	It("can be checked without saving it", func() {
		sut := forAcme()

		Expect(sut.Check(context.Background(), []byte("one"))).To(Succeed())

		Expect(sut.List(context.Background(), sut.acme)).To(BeEmpty())
	})
})

var errNoProcess = errors.New("no process")

// specsSUT are the specs of Acme, whose admin is Eva.
type specsSUT struct {
	*specs.Specs

	acme, eva uuid.UUID
	now       time.Time
	problems  []string
	checked   error
}

func forAcme() *specsSUT {
	store := inmemory.New()
	s := &specsSUT{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	clock := func() time.Time { return s.now }
	users := accounts.New(store, clock)
	acme, err := users.CreateOrganization(context.Background(), "Acme")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	eva, err := users.CreateUser(context.Background(), "eva@acme.example")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(users.AddMember(context.Background(), acme.ID, eva.ID, accounts.Admin)).WithOffset(1).To(Succeed())
	s.acme, s.eva = acme.ID, eva.ID
	s.Specs = specs.New(store, clock, func(context.Context, []byte) ([]string, error) { return s.problems, s.checked })
	return s
}

func (s *specsSUT) FindProblems(problems ...string) { s.problems = problems }

func (s *specsSUT) Save(spec, document string) (specs.Version, bool, error) {
	return s.Specs.Save(context.Background(), s.eva, s.acme, spec, []byte(document))
}
