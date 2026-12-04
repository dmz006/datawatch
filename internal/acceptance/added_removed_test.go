package acceptance

import "testing"

// An item added after the list was fixed and then removed is a removed item:
// the list is not done until someone other than the worker reviews it.
func TestAnItemAddedThenRemovedStillWaitsForReview(t *testing.T) {
	w := addedWorld(t, addItem("more", "the files are listed"), EditInput{Remove: []string{"more"}})
	wantStatus(t, w.answered(), StatusChangedList)
}
