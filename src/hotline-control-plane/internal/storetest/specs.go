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
	It("makes the next version of a spec once the latest is ready", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")

		first := newSpec(acme, "stripe")
		Expect(sut.AddSpec(context.Background(), eva.ID, first, linkTo("one"))).To(Equal(first))
		again, err := sut.StartSpecVersion(context.Background(), eva.ID, acme.ID, first.Spec, uuid.NewV7(), linkTo("another"), noon().Add(time.Minute))
		Expect(err).NotTo(HaveOccurred())
		Expect(again).To(Equal(first))
		ready := sut.Ready(acme, eva, "stripe", "one")
		next := uuid.NewV7()
		second, err := sut.StartSpecVersion(context.Background(), eva.ID, acme.ID, first.Spec, next, linkTo("two"), noon())
		Expect(err).NotTo(HaveOccurred())
		other := sut.Start(acme, eva, "s3", "three")

		Expect(ready).To(And(HaveField("ID", first.ID), HaveField("Number", 1)))
		Expect(second).To(Equal(specs.Version{
			ID: next, Organization: acme.ID, Spec: first.Spec, SpecName: "stripe", Number: 2, State: specs.Waiting, Problems: []string{}, Changes: []string{}, CreatedAt: noon(),
		}))
		Expect(sut.Specs(context.Background(), acme.ID)).To(Equal([]specs.Version{other, second}))
		Expect(sut.SpecVersions(context.Background(), acme.ID, first.Spec)).To(Equal([]specs.Version{second, ready}))
		Expect(sut.SpecVersion(context.Background(), acme.ID, first.ID)).To(Equal(ready))
	})

	It("has one spec of a name in an organization", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		sut.Start(acme, eva, "stripe", "one")

		_, err := sut.AddSpec(context.Background(), eva.ID, newSpec(acme, "stripe"), linkTo("two"))
		Expect(err).To(MatchError(specs.ErrNameTaken))

		sut.TakesNoFile("two", noon())
	})

	It("takes the file of a version again and again, until its upload ends", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		version := sut.Start(acme, eva, "stripe", "link")
		Expect(sut.SpecFile(context.Background(), acme.ID, version.ID)).To(BeNil())

		Expect(sut.SpecUploadOrganization(context.Background(), uploadOf("link"), noon())).To(Equal(acme.ID))
		Expect(sut.PutSpecFile(context.Background(), uploadOf("link"), []byte("one"), noon())).To(Succeed())
		Expect(sut.PutSpecFile(context.Background(), uploadOf("link"), []byte("\x00two\xff\r\n"), noon())).To(Succeed())

		Expect(sut.SpecVersion(context.Background(), acme.ID, version.ID)).To(And(HaveField("Size", 7), HaveField("State", specs.Waiting)))
		Expect(sut.SpecFile(context.Background(), acme.ID, version.ID)).To(BeEquivalentTo("\x00two\xff\r\n"))
		sut.TakesNoFile("link", noon().Add(time.Hour))
		sut.TakesNoFile("another", noon())
		sut.Start(acme, eva, "stripe", "newer")
		sut.TakesNoFile("link", noon())
	})

	It("checks each version once, the one asked for first before the others", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		later := sut.Uploaded(acme, eva, "later", "2")
		first := sut.Uploaded(acme, eva, "first", "1")
		asked, err := sut.AskSpecCheck(context.Background(), eva.ID, acme.ID, first.ID, noon())
		Expect(err).NotTo(HaveOccurred())
		Expect(asked).To(And(HaveField("State", specs.Checking), HaveField("Size", 1)))
		_, err = sut.AskSpecCheck(context.Background(), eva.ID, acme.ID, later.ID, noon().Add(time.Second))
		Expect(err).NotTo(HaveOccurred())

		for _, document := range []string{"1", "2"} {
			version, file, err := sut.BeginSpecWork(context.Background(), specs.Checking, noon())
			Expect(err).NotTo(HaveOccurred())
			Expect(file).To(BeEquivalentTo(document))
			Expect(version.State).To(Equal(specs.Checking))
		}
		_, _, err = sut.BeginSpecWork(context.Background(), specs.Checking, noon())
		Expect(err).To(MatchError(specs.ErrNotFound))
	})

	It("gives a version no file and no other check once its check is asked for", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		sut.Uploaded(acme, eva, "stripe", "one")
		version := sut.Check(acme, eva, "stripe")

		sut.TakesNoFile("one", noon())
		_, err := sut.AskSpecCheck(context.Background(), eva.ID, acme.ID, version.ID, noon())
		Expect(err).To(MatchError(specs.ErrChecking))
		_, err = sut.StartSpecVersion(context.Background(), eva.ID, acme.ID, version.Spec, uuid.NewV7(), linkTo("more"), noon())
		Expect(err).To(MatchError(specs.ErrChecking))
	})

	It("has a version that failed take another file, or the same check again", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		sut.Uploaded(acme, eva, "stripe", "one")
		version := sut.Check(acme, eva, "stripe")
		Expect(sut.EndSpecCheck(context.Background(), version.ID, noon(), problems("no openapi line", `"quoted" ž`))).To(Succeed())
		Expect(sut.SpecVersion(context.Background(), acme.ID, version.ID)).To(And(
			HaveField("State", specs.Failed), HaveField("Problems", []string{"no openapi line", `"quoted" ž`})))

		sut.Check(acme, eva, "stripe")
		Expect(sut.EndSpecCheck(context.Background(), version.ID, noon(), problems("no openapi line"))).To(Succeed())
		Expect(sut.EndSpecCheck(context.Background(), version.ID, noon(), specs.Result{})).To(MatchError(specs.ErrNotFound))
		sut.Uploaded(acme, eva, "stripe", "two")

		Expect(sut.SpecVersion(context.Background(), acme.ID, version.ID)).To(And(HaveField("State", specs.Waiting), HaveField("Problems", BeEmpty())))
	})

	It("keeps a converted file until the version gets another file or check", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		converted := func(version uuid.UUID) []byte {
			file, err := sut.ConvertedSpecFile(context.Background(), acme.ID, version)
			Expect(err).WithOffset(1).NotTo(HaveOccurred())
			return file
		}
		sut.Uploaded(acme, eva, "stripe", "old")
		version := sut.Check(acme, eva, "stripe")
		Expect(converted(version.ID)).To(BeNil())
		half := specs.Result{Problems: []string{"no paths"}, Converted: []byte("new\x00"), Changes: []string{"the version", "nullable"}}

		Expect(sut.EndSpecCheck(context.Background(), version.ID, noon(), half)).To(Succeed())
		Expect(sut.SpecVersion(context.Background(), acme.ID, version.ID)).To(And(HaveField("State", specs.Failed), HaveField("Changes", half.Changes)))
		Expect(converted(version.ID)).To(BeEquivalentTo("new\x00"))
		Expect(sut.SpecFile(context.Background(), acme.ID, version.ID)).To(BeEquivalentTo("old"))

		Expect(sut.Check(acme, eva, "stripe").Changes).To(BeEmpty())
		Expect(converted(version.ID)).To(BeNil())
		Expect(sut.EndSpecCheck(context.Background(), version.ID, noon(), half)).To(Succeed())
		Expect(sut.Uploaded(acme, eva, "stripe", "another").Changes).To(BeEmpty())
		Expect(converted(version.ID)).To(BeNil())
	})

	It("fetches a version that is imported, and then checks it", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		first := newSpec(acme, "stripe")

		added, err := sut.AddSpec(context.Background(), eva.ID, first, at(address))
		Expect(err).NotTo(HaveOccurred())
		Expect(added).To(Equal(first.Import(address)))
		Expect(sut.SpecVersion(context.Background(), acme.ID, first.ID)).To(Equal(added))
		_, _, err = sut.BeginSpecWork(context.Background(), specs.Checking, noon())
		Expect(err).To(MatchError(specs.ErrNotFound))
		fetching, file, err := sut.BeginSpecWork(context.Background(), specs.Fetching, noon())
		Expect(err).NotTo(HaveOccurred())
		Expect(fetching).To(Equal(added))
		Expect(file).To(BeEmpty())
		_, _, err = sut.BeginSpecWork(context.Background(), specs.Fetching, noon())
		Expect(err).To(MatchError(specs.ErrNotFound))

		Expect(sut.EndSpecFetch(context.Background(), first.ID, noon().Add(time.Second), []byte("late"), noon())).To(MatchError(specs.ErrNotFound))
		Expect(sut.EndSpecFetch(context.Background(), first.ID, noon(), []byte("one"), noon())).To(Succeed())
		Expect(sut.EndSpecFetch(context.Background(), first.ID, noon(), []byte("again"), noon())).To(MatchError(specs.ErrNotFound))
		checking, file, err := sut.BeginSpecWork(context.Background(), specs.Checking, noon())
		Expect(err).NotTo(HaveOccurred())

		Expect(checking).To(And(HaveField("State", specs.Checking), HaveField("Size", 3), HaveField("ImportedFrom", address)))
		Expect(file).To(BeEquivalentTo("one"))
	})

	It("has the work on a version begin again when it is given back", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		first := specs.Version{Organization: acme.ID, Spec: uuid.NewV7(), SpecName: "stripe"}.Next(uuid.NewV7(), noon())
		_, err := sut.AddSpec(context.Background(), eva.ID, first, at(address))
		Expect(err).NotTo(HaveOccurred())
		begun, _, err := sut.BeginSpecWork(context.Background(), specs.Fetching, noon())
		Expect(err).NotTo(HaveOccurred())

		Expect(sut.ReturnSpecWork(context.Background(), first.ID, noon().Add(time.Second))).To(MatchError(specs.ErrNotFound))
		Expect(sut.ReturnSpecWork(context.Background(), first.ID, noon())).To(Succeed())
		Expect(sut.ReturnSpecWork(context.Background(), first.ID, noon())).To(MatchError(specs.ErrNotFound))

		again, _, err := sut.BeginSpecWork(context.Background(), specs.Fetching, noon())
		Expect(err).NotTo(HaveOccurred())
		Expect(again).To(Equal(begun))
	})

	It("checks no file with nothing in it", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		version := sut.Uploaded(acme, eva, "stripe", "")

		_, err := sut.AskSpecCheck(context.Background(), eva.ID, acme.ID, version.ID, noon())

		Expect(err).To(MatchError(specs.ErrNoFile))
	})

	It("starts a version that is being fetched again only when that ended", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		version := sut.Uploaded(acme, eva, "stripe", "old")
		start := func(source specs.Source) (specs.Version, error) {
			return sut.StartSpecVersion(context.Background(), eva.ID, acme.ID, version.Spec, uuid.NewV7(), source, noon())
		}

		imported, err := start(at(address))
		Expect(err).NotTo(HaveOccurred())
		Expect(imported).To(Equal(version.Import(address)))
		sut.TakesNoFile("old", noon())
		Expect(sut.SpecFile(context.Background(), acme.ID, version.ID)).To(BeNil())
		_, err = start(linkTo("new"))
		Expect(err).To(MatchError(specs.ErrChecking))
		_, err = sut.AskSpecCheck(context.Background(), eva.ID, acme.ID, version.ID, noon())
		Expect(err).To(MatchError(specs.ErrChecking))

		_, _, err = sut.BeginSpecWork(context.Background(), specs.Fetching, noon())
		Expect(err).NotTo(HaveOccurred())
		Expect(sut.FailSpecWork(context.Background(), specs.Checking, noon(), "not this")).To(Succeed())
		Expect(sut.FailSpecWork(context.Background(), specs.Fetching, noon(), "never came")).To(Succeed())
		Expect(sut.EndSpecFetch(context.Background(), version.ID, noon(), []byte("late"), noon())).To(MatchError(specs.ErrNotFound))
		Expect(sut.SpecVersion(context.Background(), acme.ID, version.ID)).To(And(HaveField("State", specs.Failed), HaveField("Problems", []string{"never came"})))
		_, err = start(at(address + "?2"))
		Expect(err).NotTo(HaveOccurred())
		_, _, err = sut.BeginSpecWork(context.Background(), specs.Fetching, noon())
		Expect(err).NotTo(HaveOccurred())
		Expect(sut.EndSpecCheck(context.Background(), version.ID, noon(), problems("no such host"))).To(Succeed())

		Expect(sut.Uploaded(acme, eva, "stripe", "new")).To(And(HaveField("Number", 1), HaveField("State", specs.Waiting), HaveField("ImportedFrom", "")))
	})

	It("never changes a version that is ready", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		ready := sut.Ready(acme, eva, "stripe", "one")

		sut.TakesNoFile("one", noon())
		_, err := sut.AskSpecCheck(context.Background(), eva.ID, acme.ID, ready.ID, noon())
		Expect(err).To(MatchError(specs.ErrReady))
		Expect(sut.EndSpecCheck(context.Background(), ready.ID, noon(), problems("too late"))).To(MatchError(specs.ErrNotFound))
		Expect(sut.FailSpecWork(context.Background(), specs.Checking, noon().Add(time.Hour), "too late")).To(Succeed())

		Expect(sut.SpecVersion(context.Background(), acme.ID, ready.ID)).To(Equal(ready))
	})

	It("fails the checks that began long ago, and takes no late result of them", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		sut.Uploaded(acme, eva, "stripe", "one")
		version := sut.Check(acme, eva, "stripe")
		waits := sut.Uploaded(acme, eva, "waits", "two")
		_, err := sut.AskSpecCheck(context.Background(), eva.ID, acme.ID, waits.ID, noon())
		Expect(err).NotTo(HaveOccurred())

		Expect(sut.FailSpecWork(context.Background(), specs.Checking, noon().Add(-time.Second), "never ended")).To(Succeed())
		Expect(sut.SpecVersion(context.Background(), acme.ID, version.ID)).To(HaveField("State", specs.Checking))
		Expect(sut.FailSpecWork(context.Background(), specs.Checking, noon(), "never ended")).To(Succeed())
		Expect(sut.EndSpecCheck(context.Background(), version.ID, noon(), specs.Result{})).To(MatchError(specs.ErrNotFound))

		Expect(sut.SpecVersion(context.Background(), acme.ID, version.ID)).To(And(
			HaveField("State", specs.Failed), HaveField("Problems", []string{"never ended"})))
		Expect(sut.SpecVersion(context.Background(), acme.ID, waits.ID)).To(HaveField("State", specs.Checking))
	})

	It("keeps the specs of organizations apart, also those with one name", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		bolt, bob := sut.Company("Bolt")
		sut.Ready(acme, eva, "stripe", "Acme's")
		sut.Uploaded(acme, eva, "stripe", "Acme's too")
		bolts := sut.Uploaded(bolt, bob, "stripe", "Bolt's")

		Expect(bolts.Number).To(Equal(1))
		Expect(sut.Specs(context.Background(), bolt.ID)).To(Equal([]specs.Version{bolts}))
		Expect(sut.SpecVersions(context.Background(), bolt.ID, bolts.Spec)).To(Equal([]specs.Version{bolts}))
		Expect(sut.SpecFile(context.Background(), bolt.ID, bolts.ID)).To(BeEquivalentTo("Bolt's"))
	})

	It("gives nothing where there is nothing, nor what another organization has", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		bolt, bob := sut.Company("Bolt")
		version := sut.Start(acme, eva, "stripe", "one")
		bolts := sut.Uploaded(bolt, bob, "stripe", "Bolt's")

		Expect(sut.Specs(context.Background(), uuid.NewV7())).To(Equal([]specs.Version{}))
		_, err := sut.AskSpecCheck(context.Background(), eva.ID, acme.ID, version.ID, noon())
		Expect(err).To(MatchError(specs.ErrNoFile))
		for _, spec := range []uuid.UUID{uuid.NewV7(), bolts.Spec} {
			Expect(sut.SpecVersions(context.Background(), acme.ID, spec)).To(Equal([]specs.Version{}))
			_, err := sut.StartSpecVersion(context.Background(), eva.ID, acme.ID, spec, uuid.NewV7(), linkTo("more"), noon())
			Expect(err).To(MatchError(specs.ErrNotFound))
		}
		for _, id := range []uuid.UUID{uuid.NewV7(), bolts.ID} {
			_, err := sut.SpecFile(context.Background(), acme.ID, id)
			Expect(err).To(MatchError(specs.ErrNotFound))
			_, err = sut.ConvertedSpecFile(context.Background(), acme.ID, id)
			Expect(err).To(MatchError(specs.ErrNotFound))
			_, err = sut.SpecVersion(context.Background(), acme.ID, id)
			Expect(err).To(MatchError(specs.ErrNotFound))
			_, err = sut.AskSpecCheck(context.Background(), eva.ID, acme.ID, id, noon())
			Expect(err).To(MatchError(specs.ErrNotFound))
		}
	})

	It("takes a spec from the organization's own admin alone", func() {
		sut := forSpecs(empty())
		acme, eva := sut.Company("Acme")
		_, outsider := sut.Company("Bolt")
		viewer := sut.User("zoe@acme.example")
		sut.Join(acme, viewer, accounts.Viewer)
		version := sut.Uploaded(acme, eva, "stripe", "one")

		for by, why := range map[uuid.UUID]error{viewer.ID: accounts.ErrNotAdmin, outsider.ID: accounts.ErrNotFound} {
			_, err := sut.AddSpec(context.Background(), by, newSpec(acme, "s3"), linkTo("theirs"))
			Expect(err).To(MatchError(why))
			_, err = sut.StartSpecVersion(context.Background(), by, acme.ID, version.Spec, uuid.NewV7(), linkTo("theirs"), noon())
			Expect(err).To(MatchError(why))
			_, err = sut.AskSpecCheck(context.Background(), by, acme.ID, version.ID, noon())
			Expect(err).To(MatchError(why))
		}

		Expect(sut.Specs(context.Background(), acme.ID)).To(Equal([]specs.Version{version}))
	})
}

type specsSUT struct {
	storeSUT
	specs.Store
}

func forSpecs(store AccountsAndSpecs) specsSUT { return specsSUT{forStore(store), store} }

func problems(all ...string) specs.Result { return specs.Result{Problems: all} }

func uploadOf(link string) specs.Hash { return specs.Hash(hash(link)) }

// linkTo is an upload that works for an hour.
func linkTo(link string) specs.Source {
	return specs.Source{Upload: uploadOf(link), UploadEndsAt: noon().Add(time.Hour)}
}

const address = "https://a.example/openapi.yaml"

func at(address string) specs.Source { return specs.Source{Address: address} }

// newSpec is a spec of an organization, as its first version.
func newSpec(organization accounts.Organization, name string) specs.Version {
	return specs.Version{Organization: organization.ID, Spec: uuid.NewV7(), SpecName: name}.Next(uuid.NewV7(), noon())
}

// Latest is the latest version of the spec with a name, nil without one.
func (s specsSUT) Latest(organization accounts.Organization, name string) *specs.Version {
	latest, err := s.Specs(context.Background(), organization.ID)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	for _, version := range latest {
		if version.SpecName == name {
			return &version
		}
	}
	return nil
}

// Start starts a version of the spec with a name, a new one if there is none.
// Its upload has a link, for an hour.
func (s specsSUT) Start(organization accounts.Organization, by accounts.User, name, link string) specs.Version {
	latest := s.Latest(organization, name)
	if latest == nil {
		first := newSpec(organization, name)
		Expect(s.AddSpec(context.Background(), by.ID, first, linkTo(link))).WithOffset(1).To(Equal(first))
		return first
	}
	version, err := s.StartSpecVersion(context.Background(), by.ID, organization.ID, latest.Spec, uuid.NewV7(), linkTo(link), noon())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return version
}

// Uploaded starts a version and gives it a file, which is its link too.
func (s specsSUT) Uploaded(organization accounts.Organization, by accounts.User, spec, file string) specs.Version {
	version := s.Start(organization, by, spec, file)
	Expect(s.PutSpecFile(context.Background(), uploadOf(file), []byte(file), noon())).WithOffset(1).To(Succeed())
	version, err := s.SpecVersion(context.Background(), organization.ID, version.ID)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return version
}

// Check begins the check of a spec's latest version, at noon.
func (s specsSUT) Check(organization accounts.Organization, by accounts.User, spec string) specs.Version {
	_, err := s.AskSpecCheck(context.Background(), by.ID, organization.ID, s.Latest(organization, spec).ID, noon())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	version, _, err := s.BeginSpecWork(context.Background(), specs.Checking, noon())
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(version.SpecName).WithOffset(1).To(Equal(spec))
	return version
}

// Ready makes a version with this file, checked and without a problem.
func (s specsSUT) Ready(organization accounts.Organization, by accounts.User, spec, file string) specs.Version {
	s.Uploaded(organization, by, spec, file)
	version := s.Check(organization, by, spec)
	Expect(s.EndSpecCheck(context.Background(), version.ID, noon(), specs.Result{})).WithOffset(1).To(Succeed())
	version, err := s.SpecVersion(context.Background(), organization.ID, version.ID)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(version.State).WithOffset(1).To(Equal(specs.Ready))
	return version
}

// TakesNoFile expects that a link does not work at a time.
func (s specsSUT) TakesNoFile(link string, at time.Time) {
	_, err := s.SpecUploadOrganization(context.Background(), uploadOf(link), at)
	Expect(err).WithOffset(1).To(MatchError(specs.ErrNoUpload))
	Expect(s.PutSpecFile(context.Background(), uploadOf(link), []byte("late"), at)).WithOffset(1).To(MatchError(specs.ErrNoUpload))
}
