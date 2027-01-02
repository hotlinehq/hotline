package proxyconfig

import (
	"crypto/tls"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// SecretStore is one entry of the secretStores section: a service outside
// the proxy that it logs in to itself, for secret values and certificates
// (Peter, 2027-01-01). It holds one kind of store; OpenBao is the only one
// so far.
type SecretStore struct {
	// Name is the store's name in the config.
	Name    string   `reload:"live"`
	OpenBao *OpenBao `reload:"live"`
}

// OpenBao is how to reach an OpenBao and log in to it.
type OpenBao struct {
	// Address is its http or https address, with no slash at the end.
	Address string `reload:"live"`
	// Namespace is the namespace (a walled-off part of an OpenBao) to work
	// in; empty for the top one.
	Namespace string `reload:"live"`
	// CAs are PEM certificates of certificate authorities to trust on top
	// of the proxy's own.
	CAs   []byte       `reload:"live"`
	Login OpenBaoLogin `reload:"live"`
}

// OpenBaoLogin is one way to log in to an OpenBao, and what it takes.
type OpenBaoLogin struct {
	// Way is one of the Login constants.
	Way string `reload:"live"`
	// Mount is the path the way is switched on at in the OpenBao; empty
	// for a ready token.
	Mount string `reload:"live"`
	// Role is the role to log in as; the role ID for appRole.
	Role string `reload:"live"`
	// Secret is the ready token, the secret ID of appRole or the token of
	// jwt.
	Secret string `reload:"live"`
	// Certificate is what the proxy shows to log in with certificate.
	Certificate *tls.Certificate `reload:"live"`
}

// The ways to log in to an OpenBao, as the config writes them.
const (
	LoginToken       = "token"
	LoginKubernetes  = "kubernetes"
	LoginAppRole     = "appRole"
	LoginJWT         = "jwt"
	LoginCertificate = "certificate"
)

// ReadSecret reads the fields kept at path in a store. Its error is
// ErrSecretStoreDown when the store cannot be reached or cannot answer now,
// so trying again may help; any other error is a problem of the config or
// of the store's own rules.
type ReadSecret func(store *SecretStore, path string) (map[string]string, error)

// ErrSecretStoreDown marks a secret store that cannot be reached or cannot
// answer now. A config that is fine but for values such a store keeps is
// refused with it, and not with ErrInvalid.
var ErrSecretStoreDown = errors.New("the secret store cannot be reached")

type secretStoreFile struct {
	OpenBao *openBaoFile `yaml:"openbao"`
}

type openBaoFile struct {
	Address   string `yaml:"address"`
	Namespace string `yaml:"namespace"`
	CACert    string `yaml:"caCert"`
	Login     struct {
		Token      yaml.Node `yaml:"token"`
		Kubernetes *struct {
			Role  string `yaml:"role"`
			Mount string `yaml:"mount"`
		} `yaml:"kubernetes"`
		AppRole *struct {
			RoleID   string    `yaml:"roleId"`
			SecretID yaml.Node `yaml:"secretId"`
			Mount    string    `yaml:"mount"`
		} `yaml:"appRole"`
		JWT *struct {
			Role  string    `yaml:"role"`
			Token yaml.Node `yaml:"token"`
			Mount string    `yaml:"mount"`
		} `yaml:"jwt"`
		Certificate *struct {
			Role  string    `yaml:"role"`
			Cert  yaml.Node `yaml:"cert"`
			Key   yaml.Node `yaml:"key"`
			Mount string    `yaml:"mount"`
		} `yaml:"certificate"`
	} `yaml:"login"`
}

// secretStores reads the secretStores section. Each store is in the result
// by name, also one with a problem, so what names it is not a problem too;
// one without a good address holds no OpenBao, so it is never asked.
func (l *loader) secretStores(written map[string]*secretStoreFile) map[string]*SecretStore {
	stores := map[string]*SecretStore{}
	for _, name := range slices.Sorted(maps.Keys(written)) {
		s := &SecretStore{Name: name}
		stores[name] = s
		l.section(func() {
			label := "secret store " + name
			if f := written[name]; f == nil || f.OpenBao == nil {
				l.problem("%s needs its kind, openbao", label)
				return
			}
			s.OpenBao = l.openBao(label, written[name].OpenBao)
		}, "secretStores", name)
	}
	return stores
}

// openBao reads how to reach an OpenBao, nil without a good address.
func (l *loader) openBao(label string, f *openBaoFile) *OpenBao {
	b := &OpenBao{Namespace: strings.Trim(f.Namespace, "/"), Login: l.openBaoLogin(label+": login", f)}
	u, err := url.Parse(f.Address)
	good := err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https")
	switch {
	case strings.ContainsAny(f.Address, "@?#"):
		// What stands before an @, or after the others, may be a secret,
		// also in an address that is wrong otherwise.
		l.certainProblem("%s: the address may hold no user name, password or query", label)
	case !good:
		l.problem("%s needs an address, as https://host:port", label)
	case u.Scheme == "http":
		l.warnings = append(l.warnings, label+": its address is http://, so logins and secrets travel unprotected; use https://")
	}
	if f.CACert != "" && l.machine != nil {
		b.CAs = l.authorities(label+": caCert", f.CACert)
	}
	if strings.ContainsAny(b.Namespace, "\r\n") {
		l.problem("%s: the namespace may not hold a line break", label)
	}
	if !good {
		return nil
	}
	b.Address = strings.TrimRight(f.Address, "/")
	return b
}

// openBaoLogin reads the one way to log in.
func (l *loader) openBaoLogin(label string, f *openBaoFile) OpenBaoLogin {
	var ways []OpenBaoLogin
	// secret reads a secret of a way; empty when it cannot be known here.
	secret := func(setting string, node yaml.Node) string {
		value, _, _ := l.secret(label+"."+setting, node)
		return value
	}
	if f.Login.Token.Kind != 0 {
		ways = append(ways, OpenBaoLogin{Way: LoginToken, Secret: secret("token", f.Login.Token)})
	}
	if k := f.Login.Kubernetes; k != nil {
		ways = append(ways, OpenBaoLogin{Way: LoginKubernetes, Mount: k.Mount, Role: l.needed(label+".kubernetes.role", k.Role)})
	}
	if a := f.Login.AppRole; a != nil {
		ways = append(ways, OpenBaoLogin{Way: LoginAppRole, Mount: a.Mount, Role: l.needed(label+".appRole.roleId", a.RoleID), Secret: secret("appRole.secretId", a.SecretID)})
	}
	if j := f.Login.JWT; j != nil {
		ways = append(ways, OpenBaoLogin{Way: LoginJWT, Mount: j.Mount, Role: l.needed(label+".jwt.role", j.Role), Secret: secret("jwt.token", j.Token)})
	}
	if c := f.Login.Certificate; c != nil {
		ways = append(ways, OpenBaoLogin{Way: LoginCertificate, Mount: c.Mount, Role: l.needed(label+".certificate.role", c.Role), Certificate: l.pair(label+".certificate", c.Cert, c.Key)})
	}
	if len(ways) != 1 {
		l.problem("%s needs exactly one of token, kubernetes, appRole, jwt or certificate", label)
		return OpenBaoLogin{}
	}
	way := ways[0]
	l.pathInStore(label+": mount", way.Mount)
	if way.Mount == "" {
		way.Mount = defaultMount(way.Way)
	}
	return way
}

// defaultMount is the path a way to log in is switched on at unless the
// OpenBao says otherwise.
func defaultMount(way string) string {
	switch way {
	case LoginToken:
		return ""
	case LoginAppRole:
		return "approle"
	case LoginCertificate:
		return "cert"
	}
	return way
}

// needed is a setting that may not be left out.
func (l *loader) needed(label, value string) string {
	if value == "" {
		l.problem("%s is missing", label)
	}
	return value
}

// pathInStore checks a path the config names in a store: it becomes part
// of an address, so it may not lead out of its place there. It says
// whether the path is fine.
func (l *loader) pathInStore(label, path string) bool {
	if strings.ContainsAny(path, "?#%\\") || strings.ContainsFunc(path, func(r rune) bool { return r <= ' ' || r == 0x7f }) ||
		strings.HasPrefix(path, "/") || strings.HasSuffix(path, "/") || slices.ContainsFunc(strings.Split(path, "/"), func(part string) bool { return part == "." || part == ".." || part == "" && path != "" }) {
		l.problem("%s: %q is not a path in a secret store, such as secret/hotline/otlp", label, path)
		return false
	}
	return true
}
