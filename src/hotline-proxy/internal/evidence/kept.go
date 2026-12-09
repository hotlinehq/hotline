package evidence

import (
	"bytes"
	"crypto/x509"
	"sync"
)

// mostChains is how many chains are kept at most: usually a few hundred
// KB, and at most about 64 MB, as a vendor may show up to 256 KB of
// certificates. A
// full store starts again empty, so chains no vendor shows any more do
// not hold the room for ever; the ones in use are built again at their
// next call.
const mostChains = 256

// KeptChains is a store of the chains vendors showed, so a vendor's chain
// is built once and not on every call: turning a certificate's names into
// text took about 3.5 percent of the proxy's processor time under load (run
// 140). Calls share the chains it hands back, so a chain is never changed
// once built. Its zero value is ready to use. One lock guards it: a look-up is
// short, and a chain is built only the first time.
type KeptChains struct {
	mu     sync.Mutex
	chains map[string]*CertificateChain
}

// Of is the chain of certificates, the first one's own first, built the
// first time and kept after. It is looked up by the first certificate and
// handed back only when every certificate above it is the same too.
func (k *KeptChains) Of(certificates []*x509.Certificate) *CertificateChain {
	leaf := certificates[0].Raw
	k.mu.Lock()
	kept, ok := k.chains[string(leaf)]
	k.mu.Unlock()
	if ok && kept.holds(certificates) {
		return kept
	}
	chain := ChainOf(certificates)
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.chains == nil || len(k.chains) >= mostChains {
		k.chains = make(map[string]*CertificateChain)
	}
	k.chains[string(leaf)] = chain
	return chain
}

// holds says whether the chain is made of exactly these certificates.
func (v *CertificateChain) holds(certificates []*x509.Certificate) bool {
	if len(v.chain) != len(certificates) {
		return false
	}
	for i, certificate := range certificates {
		if !bytes.Equal(v.chain[i], certificate.Raw) {
			return false
		}
	}
	return true
}
