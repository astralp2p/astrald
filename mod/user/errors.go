package user

import "errors"

// ErrInvalidTier answers a tier argument that names no tier.
var ErrInvalidTier = errors.New("invalid tier: want member, trusted or privileged_member")
