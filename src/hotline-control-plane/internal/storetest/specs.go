package storetest

import (
	"context"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/specs"
)

// AccountsAndSpecs is one store of both, as the admins of the one change the
// other.
type AccountsAndSpecs interface {
	accounts.Store
	specs.Store
}

// KeepsSpecs are the tests of what every specs.Store does.
func KeepsSpecs(empty func() AccountsAndSpecs) {
	It("counts the versions of each spec, and gives back each document as it came", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")

		first := sut.SpecVersion(acme, eva, "stripe", "one")
		second := sut.SpecVersion(acme, eva, "stripe", "\x00two\xff\r\n")
		other := sut.SpecVersion(acme, eva, "s3", "one")

		Expect(first).To(Equal(specs.Version{Organization: acme.ID, Spec: "stripe", Number: 1, Size: 3, CreatedAt: noon()}))
		Expect(second).To(And(HaveField("Number", 2), HaveField("Size", 7)))
		Expect(other.Number).To(Equal(1))
		Expect(sut.Specs(context.Background(), acme.ID)).To(Equal([]specs.Version{other, second}))
		Expect(sut.SpecVersions(context.Background(), acme.ID, "stripe")).To(Equal([]specs.Version{second, first}))
		Expect(sut.SpecDocument(context.Background(), acme.ID, "stripe", 1)).To(BeEquivalentTo("one"))
		Expect(sut.SpecDocument(context.Background(), acme.ID, "stripe", 2)).To(BeEquivalentTo("\x00two\xff\r\n"))
	})

	It("makes no version of a document that is the same as the latest", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		first := sut.SpecVersion(acme, eva, "stripe", "one")

		again, isNew, err := sut.AddSpecVersion(context.Background(), eva.ID, acme.ID, "stripe", []byte("one"), noon().Add(time.Hour))

		Expect(err).NotTo(HaveOccurred())
		Expect(isNew).To(BeFalse())
		Expect(again).To(Equal(first))
		sut.SpecVersion(acme, eva, "stripe", "two")
		Expect(sut.SpecVersion(acme, eva, "stripe", "one").Number).To(Equal(3), "one that is the same as an older")
	})

	It("keeps the specs of organizations apart, also those with one name", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		bolt, bob := sut.Company("Bolt")
		sut.SpecVersion(acme, eva, "stripe", "Acme's")
		sut.SpecVersion(acme, eva, "stripe", "Acme's too")
		bolts := sut.SpecVersion(bolt, bob, "stripe", "Bolt's")

		Expect(bolts.Number).To(Equal(1))
		Expect(sut.Specs(context.Background(), bolt.ID)).To(Equal([]specs.Version{bolts}))
		Expect(sut.SpecVersions(context.Background(), bolt.ID, "stripe")).To(Equal([]specs.Version{bolts}))
		Expect(sut.SpecDocument(context.Background(), bolt.ID, "stripe", 1)).To(BeEquivalentTo("Bolt's"))
	})

	It("gives nothing where there is nothing", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		sut.SpecVersion(acme, eva, "stripe", "one")

		Expect(sut.Specs(context.Background(), uuid.NewV7())).To(Equal([]specs.Version{}))
		Expect(sut.SpecVersions(context.Background(), acme.ID, "s3")).To(Equal([]specs.Version{}))
		for spec, number := range map[string]int{"stripe": 2, "s3": 1} {
			_, err := sut.SpecDocument(context.Background(), acme.ID, spec, number)
			Expect(err).To(MatchError(specs.ErrNotFound))
		}
	})

	It("takes a spec from the organization's own admin alone", func() {
		sut := forSpecs(empty())
		acme, _ := sut.Company("Acme")
		_, outsider := sut.Company("Bolt")
		viewer := sut.User("zoe@acme.example")
		sut.Join(acme, viewer, accounts.Viewer)

		for by, why := range map[uuid.UUID]error{viewer.ID: accounts.ErrNotAdmin, outsider.ID: accounts.ErrNotFound} {
			_, _, err := sut.AddSpecVersion(context.Background(), by, acme.ID, "stripe", []byte("one"), noon())
			Expect(err).To(MatchError(why))
		}

		Expect(sut.Specs(context.Background(), acme.ID)).To(BeEmpty())
	})
}

type specsSUT struct {
	storeSUT
	specs.Store
}

func forSpecs(store AccountsAndSpecs) specsSUT { return specsSUT{forStore(store), store} }

// SpecVersion stores a document that has to become a new version.
func (s specsSUT) SpecVersion(organization accounts.Organization, by accounts.User, spec, document string) specs.Version {
	version, isNew, err := s.AddSpecVersion(context.Background(), by.ID, organization.ID, spec, []byte(document), noon())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(isNew).WithOffset(1).To(BeTrue())
	return version
}
