package autonomous

// VerifierSlots is the verifier capacity: the slots the ledger admits verifier
// sessions on, how many are taken and how many are free.
type VerifierSlots struct {
	Total int `json:"total"`
	InUse int `json:"in_use"`
	Free  int `json:"free"`
}
