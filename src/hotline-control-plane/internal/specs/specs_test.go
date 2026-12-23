package specs_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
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

		first, err := sut.Create(context.Background(), sut.eva, sut.acme, "stripe", "")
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

		Expect(sut.File(context.Background(), sut.acme, first.Version.ID)).To(Equal(specs.Download{Name: "stripe-1.yaml", File: []byte("one")}))
	})

	DescribeTable("has a file that is called by what is in it",
		func(file, name string) {
			sut := forAcme()
			first := sut.Spec("stripe")
			Expect(sut.StoreFile(context.Background(), first.Token, []byte(file))).To(Succeed())

			Expect(sut.File(context.Background(), sut.acme, first.Version.ID)).To(HaveField("Name", name))
		},
		Entry("YAML", "openapi: 3.2.0", "stripe-1.yaml"),
		Entry("JSON", "\n { }", "stripe-1.json"),
		Entry("an archive of several files", "PK\x03\x04", "stripe-1.zip"),
	)

	It("has its file as one, also when it came as several", func() {
		sut := forAcme()
		first := sut.Spec("stripe")
		joined := func() (specs.Download, error) {
			return sut.JoinedFile(context.Background(), sut.acme, first.Version.ID)
		}
		upload := func(file string) {
			Expect(sut.StoreFile(context.Background(), first.Token, []byte(file))).To(Succeed())
		}
		_, err := joined()
		Expect(err).To(MatchError(specs.ErrNoFile))

		upload("one")
		Expect(joined()).To(Equal(specs.Download{Name: "stripe-1-joined.yaml", File: []byte("one")}))
		upload("split")
		Expect(joined()).To(HaveField("File", []byte("whole")))
		upload("torn")
		_, err = joined()
		Expect(err).To(MatchError(specs.ErrNotJoined))
	})

	It("says what changed between two versions, joined into one file each", func() {
		sut := forAcme()
		first := sut.Ready("stripe", "split")
		second := sut.Next(first, "one")
		Expect(sut.Differences(context.Background(), sut.acme, first.ID, second.ID)).To(Equal([]specs.Difference{{Before: "whole", After: "one"}}))
	})

	It("compares no versions that are not ready, of another spec or that are not there", func() {
		sut := forAcme()
		first := sut.Ready("stripe", "one")
		differences := func(older, newer uuid.UUID) error {
			_, err := sut.Differences(context.Background(), sut.acme, older, newer)
			return err
		}
		waiting := sut.Next(first, "")

		Expect(differences(first.ID, waiting.ID)).To(MatchError(specs.ErrNotReady))
		Expect(differences(waiting.ID, first.ID)).To(MatchError(specs.ErrNotReady))
		Expect(differences(first.ID, sut.Ready("adyen", "one").ID)).To(MatchError(specs.ErrOtherSpec))
		Expect(differences(first.ID, uuid.NewV7())).To(MatchError(specs.ErrNotFound))
		Expect(differences(first.ID, first.ID)).To(SatisfyAll(MatchError(specs.ErrNotCompared), MatchError(errAlike)))
	})

	It("gives no file and compares nothing while the store is down", func() {
		store := &frailStore{Store: inmemory.New()}
		sut := forAcmeWith(store, nil, nil)
		first := sut.Ready("stripe", "one")
		store.down.Store(true)

		_, err := sut.JoinedFile(context.Background(), sut.acme, first.ID)
		Expect(err).To(MatchError(errStoreDown))
		_, err = sut.Differences(context.Background(), sut.acme, first.ID, first.ID)
		Expect(err).To(MatchError(errStoreDown))
	})

	It("joins one file at a time, and none for a caller who left", func() {
		sut := forAcme()
		ready := sut.Ready("adyen", "one")
		first := sut.Spec("stripe")
		Expect(sut.StoreFile(context.Background(), first.Token, []byte("slow"))).To(Succeed())
		joined := make(chan error)
		go func() {
			_, err := sut.JoinedFile(context.Background(), sut.acme, first.Version.ID)
			joined <- err
		}()
		Eventually(sut.slow).Should(Receive())

		left, leave := context.WithCancel(context.Background())
		leave()
		_, err := sut.JoinedFile(left, sut.acme, first.Version.ID)
		Expect(err).To(MatchError(context.Canceled))
		_, err = sut.Differences(left, sut.acme, ready.ID, ready.ID)
		Expect(err).To(MatchError(context.Canceled))

		sut.slow <- struct{}{}
		Eventually(joined).Should(Receive(BeNil()))
	})

	It("has no file when there is no such version", func() {
		sut := forAcme()

		_, err := sut.File(context.Background(), sut.acme, uuid.NewV7())

		Expect(err).To(MatchError(specs.ErrNotFound))
	})

	It("has a link of its own each time it is started", func() {
		sut := forAcme()
		first := sut.Spec("stripe")

		second, err := sut.Start(context.Background(), sut.eva, sut.acme, first.Version.Spec, "")

		Expect(err).NotTo(HaveOccurred())
		Expect(second.Version).To(Equal(first.Version))
		Expect(sut.StoreFile(context.Background(), first.Token, []byte("one"))).To(MatchError(specs.ErrNoUpload))
		Expect(sut.StoreFile(context.Background(), second.Token, []byte("two"))).To(Succeed())
	})

	It("is imported from an https address alone, with no login in it", func() {
		sut := forAcme()

		for _, address := range []string{"http://a.example/a", "https://", "https:///a", "https://:443/a", "https://eva:secret@a.example/a", "https://a.example/a#b", "https://a.example/a#", "ftp://a.example", "a.yaml", "https://a.example/%zz", "https://a.example/" + strings.Repeat("a", 2000)} {
			_, err := sut.Create(context.Background(), sut.eva, sut.acme, "stripe", address)
			Expect(err).To(MatchError(specs.ErrAddress), address)
		}

		imported, err := sut.Create(context.Background(), sut.eva, sut.acme, "stripe", "https://a.example:8443/a?b=c")
		Expect(err).NotTo(HaveOccurred())
		Expect(imported.Token).To(BeEmpty())
		Expect(imported.Version).To(And(HaveField("State", specs.Fetching), HaveField("ImportedFrom", "https://a.example:8443/a?b=c")))
	})

	It("is not started or checked by who is no admin", func() {
		sut := forAcme()
		version := sut.Spec("stripe").Version

		upload, err := sut.Create(context.Background(), uuid.NewV7(), sut.acme, "s3", "")
		Expect(err).To(MatchError(accounts.ErrNotFound))
		Expect(upload).To(BeZero())
		upload, err = sut.Start(context.Background(), uuid.NewV7(), sut.acme, version.Spec, "")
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

	store     store
	acme, eva uuid.UUID
	now       time.Time
	// slow says when a slow join begins, and is told when it may end.
	slow chan struct{}
}

func forAcme() *specsSUT {
	return forAcmeWith(inmemory.New(), func([]byte) specs.Result { return specs.Result{} }, nil)
}

// store is one store of accounts and specs.
type store interface {
	accounts.Store
	specs.Store
}

func forAcmeWith(store store, check func([]byte) specs.Result, fetch func(context.Context, string) ([]byte, error)) *specsSUT {
	s := &specsSUT{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC), slow: make(chan struct{})}
	clock := func() time.Time { return s.now }
	users := accounts.New(store, clock)
	acme, err := users.CreateOrganization(context.Background(), "Acme")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	eva, err := users.CreateUser(context.Background(), "eva@acme.example")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(users.AddMember(context.Background(), acme.ID, eva.ID, accounts.Admin)).WithOffset(1).To(Succeed())
	s.store, s.acme, s.eva = store, acme.ID, eva.ID
	s.Specs = specs.New(store, clock, check, s.join, compareSample, fetch)
	return s
}

var errAlike = errors.New("they are alike")

// compareSample gives both files as one difference, and cannot compare a file with itself.
func compareSample(older, newer []byte) ([]specs.Difference, error) {
	if bytes.Equal(older, newer) {
		return nil, errAlike
	}
	return []specs.Difference{{Before: string(older), After: string(newer)}}, nil
}

var errMissing = errors.New("a file is missing")

// join is joinSample, but "slow" takes until the test lets it end.
func (s *specsSUT) join(file []byte) ([]byte, error) {
	if string(file) == "slow" {
		s.slow <- struct{}{}
		<-s.slow
	}
	return joinSample(file)
}

// joinSample joins what is "split", and cannot join what is "torn".
func joinSample(file []byte) ([]byte, error) {
	switch string(file) {
	case "split":
		return []byte("whole"), nil
	case "torn":
		return nil, errMissing
	}
	return file, nil
}

// Ready makes a spec whose first version is ready with a file.
func (s *specsSUT) Ready(name, file string) specs.Version { return s.ready(s.Spec(name), file) }

// Next starts the next version of a spec, which is ready when it has a file.
func (s *specsSUT) Next(after specs.Version, file string) specs.Version {
	next, err := s.Start(context.Background(), s.eva, s.acme, after.Spec, "")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	if file == "" {
		return next.Version
	}
	return s.ready(next, file)
}

func (s *specsSUT) ready(upload specs.Upload, file string) specs.Version {
	ctx := context.Background()
	Expect(s.StoreFile(ctx, upload.Token, []byte(file))).WithOffset(2).To(Succeed())
	_, err := s.StartCheck(ctx, s.eva, s.acme, upload.Version.ID)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	_, _, err = s.store.BeginSpecWork(ctx, specs.Checking, s.now)
	Expect(err).WithOffset(2).NotTo(HaveOccurred())
	Expect(s.store.EndSpecCheck(ctx, upload.Version.ID, s.now, specs.Result{})).WithOffset(2).To(Succeed())
	return upload.Version
}

// Spec makes a spec.
func (s *specsSUT) Spec(name string) specs.Upload {
	upload, err := s.Create(context.Background(), s.eva, s.acme, name, "")
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return upload
}
