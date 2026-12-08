package sourcetext

// Replacement substitutes text in a half-open range of the current source.
type Replacement struct {
	Start, End Position
	Text       string
}
