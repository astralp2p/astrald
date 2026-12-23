package nodes

import "testing"

func TestErrBufferEmptyErrorAndWait(t *testing.T) {
	ch := make(chan struct{})
	e := &ErrBufferEmpty{ch: ch}

	if got := e.Error(); got != "buffer empty" {
		t.Errorf("Error() = %q; want %q", got, "buffer empty")
	}
	if e.Wait() != ch {
		t.Error("Wait() does not answer the carried channel")
	}
}
