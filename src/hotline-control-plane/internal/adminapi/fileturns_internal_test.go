package adminapi

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	. "github.com/onsi/gomega"
)

// These are plain Go tests, as synctest needs the *testing.T of one.

func TestAnOrganizationSendsOneFileAtATimeAndGetsAnother(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, sut, acme := NewWithT(t), newFileTurns(), uuid.NewV7()
		sent, err := sut.take(t.Context(), fileTurn{acme, http.MethodPut})
		g.Expect(err).NotTo(HaveOccurred())
		got, err := sut.take(t.Context(), fileTurn{acme, http.MethodGet})
		g.Expect(err).NotTo(HaveOccurred())

		began := time.Now()
		_, err = sut.take(t.Context(), fileTurn{acme, http.MethodPut})
		g.Expect(err).To(MatchError(errTooManyFiles))
		g.Expect(time.Since(began)).To(Equal(longestFileWait))

		time.AfterFunc(time.Second, sent)
		began = time.Now()
		again, err := sut.take(t.Context(), fileTurn{acme, http.MethodPut})
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(time.Since(began)).To(Equal(time.Second))
		again()
		got()
		g.Expect(sut.all).To(BeEmpty())
	})
}

func TestAnOrganizationGetsAFewFilesAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, sut, acme := NewWithT(t), newFileTurns(), fileTurn{uuid.NewV7(), http.MethodGet}
		for range downloadsAtOnce {
			_, err := sut.take(t.Context(), acme)
			g.Expect(err).NotTo(HaveOccurred())
		}

		_, err := sut.take(t.Context(), acme)

		g.Expect(err).To(MatchError(errTooManyFiles))
	})
}

func TestAllOrganizationsTogetherHoldSoManyFiles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, sut := NewWithT(t), newFileTurns()
		var first func()
		for range filesAtOnce {
			done, err := sut.take(t.Context(), fileTurn{uuid.NewV7(), http.MethodPut})
			g.Expect(err).NotTo(HaveOccurred())
			first = done
		}
		acme := fileTurn{uuid.NewV7(), http.MethodPut}

		_, err := sut.take(t.Context(), acme)
		g.Expect(err).To(MatchError(errTooManyFiles))
		first()

		_, err = sut.take(t.Context(), acme)
		g.Expect(err).NotTo(HaveOccurred(), "the turn of its own was given back")
	})
}

func TestACallerWhoLeavesWaitsNoLonger(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g, sut, turn := NewWithT(t), newFileTurns(), fileTurn{uuid.NewV7(), http.MethodPut}
		_, err := sut.take(t.Context(), turn)
		g.Expect(err).NotTo(HaveOccurred())
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		_, err = sut.take(ctx, turn)

		g.Expect(err).To(MatchError(context.DeadlineExceeded))
	})
}
