package port

type RuntimePlugin struct {
	Available bool     `json:"available"`
	Features  []string `json:"features"`
	Version   string   `json:"version,omitempty"`
}

type RuntimeReporter interface{ RuntimePlugin() (RuntimePlugin, bool) }
