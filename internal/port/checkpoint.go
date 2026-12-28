package port

// CheckpointRange is supplied from case history, never from the HTTP request.
type CheckpointRange struct {
	Base, Head     string
	AllowProtected bool
}
