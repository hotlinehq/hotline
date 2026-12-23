package accounts_test

import (
	"context"
	"encoding/base64"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
)

var _ = Describe("A signed link", func() {
	It("says what it is for until it ends, at every copy of the control plane", func() {
		sut := forLoginsOfEva()
		other := sut.AnotherControlPlane()
		link := sut.LinkFor("a file")

		Expect(sut.ReadLink(link)).To(Equal("a file"))
		Expect(other.ReadLink(link)).To(Equal("a file"))
		sut.After(15*time.Minute - time.Second)
		Expect(sut.ReadLink(link)).To(Equal("a file"))
		sut.After(time.Second)

		_, err := sut.ReadLink(link)
		Expect(err).To(MatchError(accounts.ErrLink))
	})

	It("works on after the key changed", func() {
		sut := forLoginsOfEva()
		sut.After(12*time.Hour - time.Minute)
		link := sut.LinkFor("a file")

		sut.After(10 * time.Minute)

		Expect(sut.ReadLink(link)).To(Equal("a file"))
	})

	It("is refused when somebody made it up or changed it, or when it is the token of a session", func() {
		sut := forLoginsOfEva()
		changed, err := base64.RawURLEncoding.DecodeString(sut.LinkFor("a file"))
		Expect(err).NotTo(HaveOccurred())
		changed[16] = 'A'

		for _, link := range []string{"", "%", "c2hvcnQ", base64.RawURLEncoding.EncodeToString(changed), sut.Token()} {
			_, err := sut.ReadLink(link)
			Expect(err).To(MatchError(accounts.ErrLink), link)
		}
	})

	It("is no token of a session, even when it is as long", func() {
		sut := forLoginsOfEva()

		_, _, err := sut.Session(sut.LinkFor(string(make([]byte, 33))))

		Expect(err).To(MatchError(accounts.ErrNoSession))
	})

	It("is neither made nor read when there is no key", func() {
		sut := forLoginsOfEva()
		sut.store.down = "SessionKeys"

		_, _, err := sut.accounts.SignLink(context.Background(), nil)
		_, readErr := sut.ReadLink("a")

		Expect(err).To(HaveOccurred())
		Expect(readErr).To(And(HaveOccurred(), Not(MatchError(accounts.ErrLink))))
	})
})

func (s loginsSUT) LinkFor(what string) string {
	link, ends, err := s.accounts.SignLink(context.Background(), []byte(what))
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(ends).WithOffset(1).To(Equal(s.now.Add(15 * time.Minute)))
	return link
}

func (s loginsSUT) ReadLink(link string) (string, error) {
	what, err := s.accounts.ReadLink(context.Background(), link)
	return string(what), err
}
