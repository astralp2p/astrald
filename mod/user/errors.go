package user

import "errors"

// ErrInvalidTier answers a tier argument that names no tier.
var ErrInvalidTier = errors.New("invalid tier: want member, trusted or privileged_member")

// ErrTierAboveMember answers a join request that asks for a tier above member.
var ErrTierAboveMember = errors.New("tier above member refused")

// ErrRequestExpired answers SwarmAwait when the request's Timeout passes with
// no result.
var ErrRequestExpired = errors.New("request expired")
