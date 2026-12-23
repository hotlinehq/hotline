package accounts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"time"
)

// linkUse begins what is signed for a link, so that no link passes for the
// token of a session, nor the other way round.
const linkUse = "link\x00"

// linkTimes are at the start of a link's token, as they are in signedToken.
type linkTimes struct{ Turn, Ends int64 }

// LinkLife is how long a signed link works. It is shorter than keyLetsIn, so that a
// link outlives the turn of its key.
const LinkLife = 15 * time.Minute

// SignLink makes the token of a link that works without a login, and says when it
// ends. what is all that the link is for: whoever has the token can read it. Nothing
// is stored, so the link cannot be taken back.
func (a *Accounts) SignLink(ctx context.Context, what []byte) (token string, ends time.Time, err error) {
	now := a.time()
	keys, err := a.keys.at(ctx, now)
	if err != nil {
		return "", time.Time{}, err
	}
	turn, ends := turnOf(now).Unix(), now.Add(LinkLife)
	// It fails only for a type whose size is not fixed.
	signed, _ := binary.Append([]byte(linkUse), binary.BigEndian, linkTimes{turn, ends.UnixMicro()})
	signed = append(signed, what...)
	return base64.RawURLEncoding.EncodeToString(append(signed[len(linkUse):], signature(keys[turn], signed)...)), ends, nil
}

// ReadLink gives what a link is for, or ErrLink when we did not sign it or it ended.
func (a *Accounts) ReadLink(ctx context.Context, text string) ([]byte, error) {
	now := a.time()
	keys, err := a.keys.at(ctx, now)
	if err != nil {
		return nil, err
	}
	token, err := base64.RawURLEncoding.DecodeString(text)
	var times linkTimes
	start, end := binary.Size(times), len(token)-sha256.Size
	if err != nil || end < start {
		return nil, ErrLink
	}
	// It fails only when there is too little to read.
	_, _ = binary.Decode(token, binary.BigEndian, &times)
	key, known := keys[times.Turn]
	signed := append([]byte(linkUse), token[:end]...)
	if !known || !hmac.Equal(token[end:], signature(key, signed)) || !(signedToken{Turn: times.Turn, Ends: times.Ends}).letsIn(now) {
		return nil, ErrLink
	}
	return token[start:end], nil
}
