package user

import "errors"

// ErrInvalidTier answers a tier argument that names no tier.
var ErrInvalidTier = errors.New("invalid tier: want member, trusted or privileged_member")

// ErrTierAboveMember answers a join request that asks for a tier above member.
var ErrTierAboveMember = errors.New("tier above member refused")

// ErrRequestExpired answers SwarmAwait when the request's Timeout passes with
// no result, and an answer to a request whose Timeout has passed.
var ErrRequestExpired = errors.New("request expired")

// ErrInvalidAnswer answers an answer argument that is neither approve nor
// decline.
var ErrInvalidAnswer = errors.New("invalid answer: want approve or decline")

// ErrNotAnswerable answers an approval of a request of a kind no approval is
// written for.
var ErrNotAnswerable = errors.New("request kind not answerable")

// ErrNoPower answers an approval that auth does not allow the actor.
//
// why the bare words: Control Plane reads "no power" as the refusal of an
// approval.
var ErrNoPower = errors.New("no power")
