package background

import "testing"

// A failed fetch tries again after each of fetchRetries, then is reported; a fetch that works
// starts the count again
func TestFailedFetchesTryAgainBeforeTheyAreReported(t *testing.T) {
	w := &ApplicationFetchWorker{failed: map[string]int{}}
	for i, want := range fetchRetries {
		if delay, retry := w.retryFetch("app"); !retry || delay != want {
			t.Fatalf("failure %d: %v %v, want a retry in %s", i+1, delay, retry, want)
		}
	}
	if _, retry := w.retryFetch("app"); retry {
		t.Fatal("tried again after every retry")
	}
	if _, retry := w.retryFetch("app"); !retry {
		t.Fatal("reported once, the count starts again")
	}
	w.fetched("app")
	if delay, _ := w.retryFetch("app"); delay != fetchRetries[0] {
		t.Fatalf("after a fetch that worked: %s", delay)
	}
}
