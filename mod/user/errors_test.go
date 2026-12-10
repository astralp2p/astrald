package user

import (
	"errors"
	"fmt"
	"testing"
)

func TestIsNotYetAnswerableMatchesTheTwoRefusalsAnApproverWaitsOut(t *testing.T) {
	for _, refusal := range []error{ErrNoJoinProposal, ErrJoinerNotSigned} {
		// why wrapped: a refusal crosses the query as its text alone.
		if !IsNotYetAnswerable(fmt.Errorf("remote: %v", refusal)) {
			t.Errorf("IsNotYetAnswerable(%q) = false; want true", refusal)
		}
	}
	for _, err := range []error{nil, errors.New("not permitted"), ErrNoPower} {
		if IsNotYetAnswerable(err) {
			t.Errorf("IsNotYetAnswerable(%v) = true; want false", err)
		}
	}
}
