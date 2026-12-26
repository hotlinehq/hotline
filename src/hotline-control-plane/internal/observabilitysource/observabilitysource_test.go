package observabilitysource_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
	"uuid"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/gbytes"

	"hotline-control-plane/internal/accounts"
	"hotline-control-plane/internal/grafanacloud"
	"hotline-control-plane/internal/inmemory"
	"hotline-control-plane/internal/observability"
	"hotline-control-plane/internal/observabilitysource"
	"hotline-control-plane/internal/secrets"
	"hotline-control-plane/internal/specfetch"
)

var _ = Describe("An organization's observability source", func() {
	It("is saved once each part answered with the user and the token, and shown without the token", func() {
		sut := forSources()

		Expect(sut.Save(sut.Working())).To(Succeed())

		Expect(sut.Asked()).To(ConsistOf(
			"GET /prom/api/v1/query?query=vector(1) as 123:glc_token",
			"GET /loki/api/v1/labels as 456:glc_token",
			"GET /api/search/tags with glc_token",
		))
		shown, savedAt, err := sut.Source(context.Background(), sut.acme.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(shown).To(Equal(sut.Working()))
		Expect(savedAt).To(BeTemporally("~", time.Now(), time.Minute))
	})

	It("takes the place of the one before", func() {
		sut := forSources()
		Expect(sut.Save(sut.Working())).To(Succeed())
		other := sut.Working()
		other.PushAddress = "https://otlp.other.example"

		Expect(sut.Save(other)).To(Succeed())

		Expect(sut.SourceOfAcme()).To(HaveField("PushAddress", "https://otlp.other.example"))
	})

	It("is refused, with the part, when a part does not answer or refuses the token", func() {
		sut := forSources()
		sut.backend.down = "/loki/api/v1/labels"
		err := sut.Save(sut.Working())
		Expect(err).To(MatchError(observability.ErrUnreachable))
		Expect(err).To(MatchError(ContainSubstring("logs: ")))
		Expect(sut.log).To(gbytes.Say(`observability source did not pass its test.*part=logs.*status 500`))

		sut.backend.down = ""
		sut.backend.token = "another"
		err = sut.Save(sut.Working())
		Expect(err).To(MatchError(observability.ErrRefusedToken))
		Expect(err).To(MatchError(ContainSubstring("metrics: ")))

		_, err = sut.SourceOfAcme()
		Expect(err).To(MatchError(observabilitysource.ErrNoSource))
	})

	It("is refused when a part's answer stops short", func() {
		sut := forSources()
		sut.backend.cut = "/api/search/tags"

		err := sut.Save(sut.Working())

		Expect(err).To(MatchError(observability.ErrUnreachable))
		Expect(err).To(MatchError(ContainSubstring("traces: ")))
		Expect(sut.log).To(gbytes.Say(`part=traces.*unexpected EOF`))
	})

	It("is refused when it is wrong, before a part is asked", func() {
		sut := forSources()
		source := sut.Working()
		source.PushAddress = "otlp"

		Expect(sut.Save(source)).To(MatchError(observability.ErrPushAddress))
		Expect(sut.Asked()).To(BeEmpty())
	})

	It("is not reached on our own network", func() {
		sut := forSourcesOnTheInternet()

		Expect(sut.Save(sut.Working())).To(MatchError(observability.ErrUnreachable))
	})

	It("is not reached through a redirect, which would take the token elsewhere", func() {
		sut := forSources()
		sut.backend.redirect = true

		Expect(sut.Save(sut.Working())).To(MatchError(observability.ErrUnreachable))
	})

	It("cannot be saved or read without a key for secrets", func() {
		sut := forSources()
		Expect(sut.Save(sut.Working())).To(Succeed())

		sut.StartsWithoutKey()

		Expect(sut.Save(sut.Working())).To(MatchError(observabilitysource.ErrNoKey))
		_, err := sut.SourceOfAcme()
		Expect(err).To(MatchError(observabilitysource.ErrNoKey))
		Expect(observabilitysource.IsNone(err)).To(BeTrue(), "no source can be read")
		_, err = sut.Ask()
		Expect(err).To(MatchError(observabilitysource.ErrNoKey))
	})

	It("is saved by an admin of the organization only", func() {
		sut := forSources()

		Expect(sut.SaveAsViewer(sut.Working())).To(MatchError(accounts.ErrNotAdmin))
	})

	It("answers questions from its metrics, with the user and the token", func() {
		sut := forSources()
		Expect(sut.Save(sut.Working())).To(Succeed())

		Expect(sut.Ask()).To(BeEmpty())

		Expect(sut.Asked()).To(ContainElement("POST /prom/api/v1/query_range as 123:glc_token"))
	})

	It("answers no question while there is none", func() {
		sut := forSources()

		_, err := sut.Ask()

		Expect(err).To(MatchError(observabilitysource.ErrNoSource))
	})

	It("is where the organization's proxies send, and nowhere while there is none", func() {
		sut := forSources()
		Expect(sut.PushAddressOfAcme()).To(BeEmpty())

		Expect(sut.Save(sut.Working())).To(Succeed())

		Expect(sut.PushAddressOfAcme()).To(Equal(sut.Working().PushAddress))
	})

	It("has no push address to tell without a key for secrets", func() {
		sut := forSourcesWithoutKey()

		_, err := sut.PushAddress(context.Background(), sut.acme.ID)

		Expect(err).To(MatchError(observabilitysource.ErrNoKey))
	})

	It("says why its push address cannot be read", func() {
		sut := forSources()
		Expect(sut.Save(sut.Working())).To(Succeed())

		sut.StartsWithAnotherKey()

		_, err := sut.PushAddress(context.Background(), sut.acme.ID)
		Expect(err).To(MatchError(secrets.ErrUnreadable))
	})

	It("says when what is kept is not a source", func() {
		sut := forSources()

		sut.KeepsText("not JSON")

		_, err := sut.SourceOfAcme()
		Expect(err).To(HaveOccurred())
		Expect(err).NotTo(MatchError(observabilitysource.ErrNoSource))
	})

	It("says why it cannot be read", func() {
		sut := forSources()
		Expect(sut.Save(sut.Working())).To(Succeed())

		sut.StartsWithAnotherKey()

		_, err := sut.SourceOfAcme()
		Expect(err).To(MatchError(secrets.ErrUnreadable))
	})
})

var _ = Describe("An observability source from a stack of Grafana Cloud", func() {
	It("is filled in from the stack's name and a token", func() {
		sut := forSources()

		source, err := sut.FromGrafanaCloud(context.Background(), sut.acme.ID, "acme", "glc_token")

		Expect(err).NotTo(HaveOccurred())
		Expect(source).To(Equal(observability.Source{
			PushAddress: "https://otlp-gateway-prod-eu-west-2.grafana.net/otlp",
			Metrics:     observability.Part{Address: sut.server.URL + "/api/prom", User: "1"},
			Logs:        observability.Part{Address: sut.server.URL, User: "2"},
			Traces:      observability.Part{Address: sut.server.URL + "/tempo", User: "3"},
		}))
		Expect(sut.Save(source)).To(Succeed(), "it passes its test")
	})

	It("says whether the name or the token was wrong", func() {
		sut := forSources()

		_, err := sut.FromGrafanaCloud(context.Background(), sut.acme.ID, "Acme", "glc_token")
		Expect(err).To(MatchError(grafanacloud.ErrStackName))
		_, err = sut.FromGrafanaCloud(context.Background(), sut.acme.ID, "other", "glc_token")
		Expect(err).To(MatchError(grafanacloud.ErrNoStack))
		_, err = sut.FromGrafanaCloud(context.Background(), sut.acme.ID, "acme", "glc_other")
		Expect(err).To(Equal(grafanacloud.ErrUnknownToken))
	})

	It("says only that Grafana Cloud did not answer, and why in the log", func() {
		sut := forSources()
		sut.backend.down = "/api/instances/acme"

		_, err := sut.FromGrafanaCloud(context.Background(), sut.acme.ID, "acme", "glc_token")

		Expect(err).To(Equal(observability.ErrUnreachable))
		Expect(sut.log).To(gbytes.Say(`Grafana Cloud did not give a stack.*status 500`))
	})
})

var _ = Describe("The observability source in memory", func() {
	It("answers the questions of each organization that saved none", func() {
		sut := forSources().WithSourceInMemory()

		_, err := sut.SourceOfAcme()

		Expect(err).To(MatchError(observabilitysource.ErrNoSource), "it is no saved source")
		pushAddress, isThere := sut.StandsIn(err)
		Expect(isThere).To(BeTrue())
		Expect(pushAddress).To(Equal("http://127.0.0.1:4318"))
		Expect(sut.Ask()).To(HaveLen(1))
	})

	It("answers when there is no key to read a source with", func() {
		sut := forSourcesWithoutKey().WithSourceInMemory()

		Expect(sut.Ask()).To(HaveLen(1))
	})

	It("takes the telemetry of each organization's proxies, until one saves a source", func() {
		sut := forSourcesWithoutKey().WithSourceInMemory()
		Expect(sut.PushAddressOfAcme()).To(Equal("http://127.0.0.1:4318"))

		sut = forSources().WithSourceInMemory()
		Expect(sut.Save(sut.Working())).To(Succeed())

		Expect(sut.PushAddressOfAcme()).To(Equal(sut.Working().PushAddress))
	})

	It("is not there unless the program sets it up", func() {
		sut := forSources()

		_, isThere := sut.StandsIn(observabilitysource.ErrNoSource)

		Expect(isThere).To(BeFalse())
	})

	It("gives way to a source that is saved", func() {
		sut := forSources().WithSourceInMemory()
		Expect(sut.Save(sut.Working())).To(Succeed())

		Expect(sut.Ask()).To(BeEmpty(), "the saved source heard of no proxy")
	})
})

func forSources() *sourcesSUT { return forSourcesThat(nil, theKey()) }

func forSourcesOnTheInternet() *sourcesSUT { return forSourcesThat(specfetch.PublicOnly(), theKey()) }

func forSourcesWithoutKey() *sourcesSUT { return forSourcesThat(nil) }

func theKey() secrets.Key {
	key, err := secrets.ParseKey("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	Expect(err).NotTo(HaveOccurred())
	return key
}

func forSourcesThat(connect http.RoundTripper, keys ...secrets.Key) *sourcesSUT {
	sut := &sourcesSUT{store: inmemory.New(), backend: &backend{token: "glc_token"}, log: gbytes.NewBuffer()}
	sut.server = httptest.NewServer(sut.backend)
	sut.backend.address = sut.server.URL
	DeferCleanup(sut.server.Close)
	if connect == nil {
		connect = sut.server.Client().Transport
	}
	sut.connect = connect
	ctx := context.Background()
	users := accounts.New(sut.store, time.Now)
	var err error
	sut.acme, err = users.CreateOrganization(ctx, "Acme")
	Expect(err).NotTo(HaveOccurred())
	sut.eva = member(users, sut.acme.ID, "eva@acme.example", accounts.Admin)
	sut.jan = member(users, sut.acme.ID, "jan@acme.example", accounts.Viewer)
	sut.Sources = sut.with(keys...)
	return sut
}

// stackOf is how a pretend Grafana Cloud tells of the stack acme, whose
// parts are at the backend.
func stackOf(backend string) string {
	return `{"hmInstancePromId":1,"hmInstancePromUrl":"` + backend + `","hlInstanceId":2,"hlInstanceUrl":"` + backend + `","htInstanceId":3,"htInstanceUrl":"` + backend + `"}`
}

func member(users *accounts.Accounts, organization uuid.UUID, email string, role accounts.Role) uuid.UUID {
	user, err := users.CreateUser(context.Background(), email)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	Expect(users.AddMember(context.Background(), organization, user.ID, role)).WithOffset(1).To(Succeed())
	return user.ID
}

type sourcesSUT struct {
	*observabilitysource.Sources
	store   *inmemory.Store
	server  *httptest.Server
	backend *backend
	connect http.RoundTripper
	log     *gbytes.Buffer
	acme    accounts.Organization
	eva     uuid.UUID
	jan     uuid.UUID
}

func (s *sourcesSUT) with(keys ...secrets.Key) *observabilitysource.Sources {
	return observabilitysource.New(secrets.New(s.store, time.Now, keys...), s.connect, time.Now, slog.New(slog.NewTextHandler(s.log, nil))).WithGrafanaCloudAt(s.server.URL + "/api")
}

// WithSourceInMemory gives organizations without a source of their own one in memory,
// whose answer has one series.
func (s *sourcesSUT) WithSourceInMemory() *sourcesSUT {
	s.Sources = s.WithInMemory("http://127.0.0.1:4318", pretendMemory{})
	return s
}

// KeepsText puts a text where the source is kept, as a mistake would.
func (s *sourcesSUT) KeepsText(text string) {
	Expect(secrets.New(s.store, time.Now, theKey()).Save(context.Background(), s.eva, s.acme.ID, "observability source", text)).To(Succeed())
}

func (s *sourcesSUT) StartsWithAnotherKey() {
	key, err := secrets.ParseKey("ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8=")
	Expect(err).NotTo(HaveOccurred())
	s.Sources = s.with(key)
}

// Working is a source of Acme whose parts are all at the backend: two log in with
// a user, the third with the token alone.
func (s *sourcesSUT) Working() observability.Source {
	return observability.Source{
		PushAddress: "https://otlp.acme.example/otlp",
		Metrics:     observability.Part{Address: s.server.URL + "/prom", User: "123"},
		Logs:        observability.Part{Address: s.server.URL + "/", User: "456"},
		Traces:      observability.Part{Address: s.server.URL},
	}
}

func (s *sourcesSUT) Save(source observability.Source) error {
	return s.Sources.Save(context.Background(), s.eva, s.acme.ID, source, "glc_token")
}

func (s *sourcesSUT) SaveAsViewer(source observability.Source) error {
	return s.Sources.Save(context.Background(), s.jan, s.acme.ID, source, "glc_token")
}

func (s *sourcesSUT) SourceOfAcme() (observability.Source, error) {
	source, _, err := s.Source(context.Background(), s.acme.ID)
	return source, err
}

// PushAddressOfAcme is where the proxies of Acme send their telemetry.
func (s *sourcesSUT) PushAddressOfAcme() string {
	address, err := s.PushAddress(context.Background(), s.acme.ID)
	Expect(err).WithOffset(1).NotTo(HaveOccurred())
	return address
}

func (s *sourcesSUT) StartsWithoutKey() { s.Sources = s.with() }

func (s *sourcesSUT) Ask() ([]observability.Series, error) {
	from := time.Now().Truncate(time.Minute).Add(-time.Hour)
	return s.Answer(context.Background(), s.acme.ID, observability.Question{
		Measure: observability.RequestsPerSecond, ServiceInstanceIDs: []string{"run-1"},
		From: from, Until: from.Add(time.Hour), Step: time.Minute,
	})
}

func (s *sourcesSUT) Asked() []string {
	s.backend.mu.Lock()
	defer s.backend.mu.Unlock()
	return s.backend.asked
}

// backend pretends to be Prometheus, Loki and Tempo at once.
type backend struct {
	mu    sync.Mutex
	asked []string
	// token is the one it takes, down a path that fails, and redirect sends
	// every call elsewhere.
	token    string
	down     string
	redirect bool
	// cut is a path whose answer stops before its end.
	cut string
	// address is where it is, to which the stack acme points.
	address string
}

func (b *backend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	user, token, hasUser := r.BasicAuth()
	if hasUser {
		b.asked = append(b.asked, r.Method+" "+r.URL.RequestURI()+" as "+user+":"+token)
	} else {
		token = r.Header.Get("Authorization")[len("Bearer "):]
		b.asked = append(b.asked, r.Method+" "+r.URL.RequestURI()+" with "+token)
	}
	switch {
	case b.redirect:
		http.Redirect(w, r, "https://elsewhere.example", http.StatusFound)
	case token != b.token:
		w.WriteHeader(http.StatusUnauthorized)
	case r.URL.Path == b.down:
		w.WriteHeader(http.StatusInternalServerError)
	case r.URL.Path == "/api/instances/acme":
		_, _ = w.Write([]byte(stackOf(b.address)))
	case r.URL.Path == "/api/instances/acme/connections":
		_, _ = w.Write([]byte(`{"otlpHttpUrl":"https://otlp-gateway-prod-eu-west-2.grafana.net"}`))
	case strings.HasPrefix(r.URL.Path, "/api/instances/"):
		w.WriteHeader(http.StatusNotFound)
	case r.URL.Path == b.cut:
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte(`{"status":`))
	default:
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
	}
}

type pretendMemory struct{}

func (pretendMemory) Answer(context.Context, observability.Question) ([]observability.Series, error) {
	return []observability.Series{{ServiceInstanceID: "run-1"}}, nil
}
