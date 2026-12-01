// Package runproof holds what shows that a run may be recorded complete. A
// Proof has no field another package can set, so none is made by assignment.
package runproof

// Proof's zero value is no proof.
type Proof struct{ shown bool }

// Shown reports that something shows the run may be recorded complete.
func (p Proof) Shown() bool { return p.shown }

// FromResult takes the run's own result, as read from what its launch left.
func FromResult(read, succeeded bool) Proof { return Proof{read && succeeded} }

// FromExit takes the error a child process ended with.
func FromExit(err error) Proof { return Proof{err == nil} }

// FromRunningReport takes an agent's own report, which counts only while its
// terminal is open and its shell has not come back.
func FromRunningReport(terminalOpen, shellBack bool) Proof {
	return Proof{terminalOpen && !shellBack}
}

// FromPerson takes the word of a person who set the state; by names the route.
func FromPerson(by string) Proof { return Proof{by != ""} }

// FromSavedState is for a record that arrives already ended: it was decided
// when it was written.
func FromSavedState(state string) Proof { return Proof{state == "complete"} }
