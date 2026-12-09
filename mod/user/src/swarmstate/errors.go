package swarmstate

import "errors"

var (
	ErrNotYet    = errors.New("entry rests on an entry not in the set yet")
	ErrRejected  = errors.New("entry rejected")
	ErrWrongID   = errors.New("written file has a different id")
	ErrFull      = errors.New("swarm state is full")
	ErrNoRequest = errors.New("swarm state holds no request with this id")
)
