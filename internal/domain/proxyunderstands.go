package domain

// ProxyUnderstands is what the calling proxy says it understands, each by a header it sets on its call. An earlier
// release of a proxy sets none, and is answered as it was.
type ProxyUnderstands struct {
	// PushRules is set when the proxy judges push rules.
	PushRules bool
	// Copies is set when the proxy serves the copies of a Try's arm, so it takes Policy.Copies in place of ReadOnly.
	Copies bool
}
