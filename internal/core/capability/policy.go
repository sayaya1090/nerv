package capability

// Policy is a trusted immutable binding, never supplied by a wire descriptor.
// Normalize receives detached option and provider maps. A nonempty field
// indicates a forbidden transition. Missing options have already been merged.
type Policy interface {
	ValidOptions(map[string]string) bool
	Normalize(next Selection, previous Selection, bound bool) (Selection, string)
}

// Options are denied by default for purely declarative features.
func (d Descriptor) ValidOptions(options map[string]string) bool {
	if d.Policy == nil {
		return len(options) == 0
	}
	return d.Policy.ValidOptions(options)
}

// Wire omits host-only bindings for consumers of the public v1 schema.
func (d Descriptor) Wire() Descriptor {
	d.Policy = nil
	d.ResourceOnly = false
	return d
}
