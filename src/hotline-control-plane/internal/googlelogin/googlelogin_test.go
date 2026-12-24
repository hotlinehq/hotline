package googlelogin_test

import (
	"context"
	"net/url"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/googlelogin"
	"hotline-control-plane/internal/googlelogin/pretendgoogle"
)

const callback = "https://hotline.acme.example/login/callback"

var _ = Describe("A login with Google", func() {
	It("tells who the user is", func() {
		sut := forGoogle()

		Expect(sut.LogIn("eva@gmail.com")).To(Equal(accounts.GoogleAccount{ID: "id of eva@gmail.com", Email: "eva@gmail.com"}))
	})

	It("asks Google for the email alone, and tells it none of the secret", func() {
		sut := forGoogle()

		address, secret := sut.Start()

		asked := sut.Asked(address)
		Expect(asked).To(HaveKeyWithValue("scope", []string{"openid email"}))
		Expect(asked).To(HaveKeyWithValue("redirect_uri", []string{callback}))
		Expect(asked).To(HaveKeyWithValue("code_challenge_method", []string{"S256"}))
		Expect(asked).To(HaveKeyWithValue("prompt", []string{"select_account"}))
		Expect(address).NotTo(ContainSubstring(secret))
		Expect(address).NotTo(ContainSubstring("the-client-secret"))
	})

	It("is another one each time", func() {
		sut := forGoogle()

		first, firstSecret := sut.Start()
		second, secondSecret := sut.Start()

		Expect(second).NotTo(Equal(first))
		Expect(secondSecret).NotTo(Equal(firstSecret))
	})

	It("does not finish one that was started elsewhere", func() {
		sut := forGoogle()
		_, own := sut.Start()
		anothers, _ := sut.Start()

		_, err := sut.ComeBack(own, sut.google.LogIn(anothers, "1", "mallory@gmail.com"))

		Expect(err).To(MatchError(googlelogin.ErrOtherLogin))
	})

	It("does not take a code of another login", func() {
		sut := forGoogle()
		own, secret := sut.Start()
		anothers, _ := sut.Start()
		back := sut.google.LogIn(own, "1", "eva@gmail.com")
		back.Set("code", sut.google.LogIn(anothers, "2", "mallory@gmail.com").Get("code"))

		_, err := sut.ComeBack(secret, back)

		Expect(err).To(MatchError(googlelogin.ErrNotConfirmed))
	})

	DescribeTable("refuses a note that",
		func(change func(note map[string]any)) {
			sut := forGoogle()
			sut.google.Change = change

			_, err := sut.LogIn("eva@gmail.com")

			Expect(err).To(MatchError(googlelogin.ErrNotConfirmed))
		},
		Entry("is for another login", saying("nonce", "other")),
		Entry("is for another program", saying("aud", "other.apps.googleusercontent.com")),
		Entry("comes from somebody else", saying("iss", "https://login.mallory.example")),
		Entry("is too old", saying("exp", time.Now().Add(-time.Minute).Unix())),
		Entry("cannot be read", saying("email", 7)),
	)

	It("refuses a note that Google did not sign", func() {
		sut := forGoogle()
		sut.google.ForgedKey = true

		_, err := sut.LogIn("eva@gmail.com")

		Expect(err).To(MatchError(googlelogin.ErrNotConfirmed))
	})

	It("says so when Google cannot be reached", func() {
		sut := forGoogle()
		address, secret := sut.Start()
		back := sut.google.LogIn(address, "1", "eva@gmail.com")
		sut.google.Close()

		_, err := sut.ComeBack(secret, back)

		Expect(err).To(MatchError(googlelogin.ErrNotConfirmed))
	})

	DescribeTable("believes Google only for an email that Google runs",
		func(email, company string, verified bool, refusal error) {
			sut := forGoogle()
			sut.google.Change = func(note map[string]any) {
				note["email_verified"] = verified
				if company != "" {
					note["hd"] = company
				}
			}

			account, err := sut.LogIn(email)

			if refusal != nil {
				Expect(err).To(MatchError(refusal))
				return
			}
			Expect(err).NotTo(HaveOccurred())
			Expect(account.Email).To(Equal(email))
		},
		Entry("gmail.com", "eva@gmail.com", "", true, nil),
		Entry("gmail.com in large letters", "Eva@Gmail.com", "", true, nil),
		Entry("a company account", "eva@acme.example", "acme.example", true, nil),
		Entry("somebody else's email", "eva@acme.example", "", true, googlelogin.ErrOtherEmail),
		Entry("a domain that ends like it", "eva@notgmail.com", "", true, googlelogin.ErrOtherEmail),
		Entry("one not checked", "eva@gmail.com", "", false, googlelogin.ErrOtherEmail),
		Entry("a company's not checked", "eva@acme.example", "acme.example", false, googlelogin.ErrOtherEmail),
	)
})

var _ = Describe("Google's client file", func() {
	It("may have redirect addresses of other programs", func() {
		_, err := googlelogin.New(pretendgoogle.ClientFile("http://localhost:3000/auth", callback), googlelogin.Real(), time.Now)
		Expect(err).NotTo(HaveOccurred())
	})

	DescribeTable("is refused without its content",
		func(file string) {
			_, err := googlelogin.New([]byte(file), googlelogin.Real(), time.Now)
			Expect(err).To(Equal(googlelogin.ErrClientFile))
		},
		Entry("no JSON", "secret"),
		Entry("of another type", `{"installed":{"client_id":"id","client_secret":"secret","redirect_uris":["`+callback+`"]}}`),
		Entry("without an id", `{"web":{"client_secret":"secret","redirect_uris":["`+callback+`"]}}`),
		Entry("without a secret", `{"web":{"client_id":"id","redirect_uris":["`+callback+`"]}}`),
		Entry("without our address", string(pretendgoogle.ClientFile("https://hotline.acme.example/"))),
		Entry("with two of ours", string(pretendgoogle.ClientFile(callback, "http://127.0.0.1:8090/login/callback"))),
	)
})

func saying(name string, value any) func(note map[string]any) {
	return func(note map[string]any) { note[name] = value }
}

// googleSUT is the login with Google, with a pretend Google.
type googleSUT struct {
	*googlelogin.Google

	google *pretendgoogle.Google
}

func forGoogle() googleSUT {
	google := pretendgoogle.New()
	DeferCleanup(google.Close)
	login, err := googlelogin.New(pretendgoogle.ClientFile(callback), google.Addresses(), time.Now)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return googleSUT{login, google}
}

// LogIn is a whole login of a user who chooses the account with the email.
func (s googleSUT) LogIn(email string) (accounts.GoogleAccount, error) {
	address, secret := s.Start()
	return s.ComeBack(secret, s.google.LogIn(address, "id of "+email, email))
}

func (s googleSUT) ComeBack(secret string, back url.Values) (accounts.GoogleAccount, error) {
	return s.Finish(context.Background(), secret, back.Get("state"), back.Get("code"))
}

// Asked is what the address that a login starts with asks Google for.
func (s googleSUT) Asked(address string) url.Values {
	parsed, err := url.Parse(address)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return parsed.Query()
}
