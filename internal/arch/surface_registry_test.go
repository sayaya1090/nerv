package arch_test

// SurfaceSpec declares the mandatory security metadata for CLI subcommands.
// HTTP endpoints are declared once in `internal/adapter/web/route_registry.go` (`web.HTTPRouteSpecs()`),
// which serves as the single source of truth for routing, workspace isolation, and surface security audits.
// Adding a new CLI subcommand without registering its Zone, AuthRequired, and Mutates properties here
// immediately fails `TestSurfaceRegistryCompletenessAndAuthInvariants`.
type SurfaceSpec struct {
	Surface      string // "cli"
	ID           string // e.g. "decide"
	ZoneScope    string // "secure_only" | "open_only" | "zone_param" | "local_operator"
	AuthRequired bool
	Mutates      bool
}

var RegisteredCLISubcommands = map[string]SurfaceSpec{
	"__netbridge": {Surface: "cli", ID: "__netbridge", ZoneScope: "secure_only", AuthRequired: false, Mutates: false},
	"init":        {Surface: "cli", ID: "init", ZoneScope: "local_operator", AuthRequired: false, Mutates: true},
	"doctor":      {Surface: "cli", ID: "doctor", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"agent":       {Surface: "cli", ID: "agent", ZoneScope: "local_operator", AuthRequired: false, Mutates: true},
	"agents":      {Surface: "cli", ID: "agents", ZoneScope: "local_operator", AuthRequired: false, Mutates: true},
	"status":      {Surface: "cli", ID: "status", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"cases":       {Surface: "cli", ID: "cases", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"archetypes":  {Surface: "cli", ID: "archetypes", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"templates":   {Surface: "cli", ID: "templates", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"seat":        {Surface: "cli", ID: "seat", ZoneScope: "local_operator", AuthRequired: false, Mutates: true},
	"seats":       {Surface: "cli", ID: "seats", ZoneScope: "zone_param", AuthRequired: false, Mutates: false},
	"hub":         {Surface: "cli", ID: "hub", ZoneScope: "zone_param", AuthRequired: false, Mutates: true},
	"pact":        {Surface: "cli", ID: "pact", ZoneScope: "local_operator", AuthRequired: false, Mutates: true},
	"case":        {Surface: "cli", ID: "case", ZoneScope: "local_operator", AuthRequired: false, Mutates: true},
	"feedback":    {Surface: "cli", ID: "feedback", ZoneScope: "zone_param", AuthRequired: false, Mutates: true},
	"issue":       {Surface: "cli", ID: "issue", ZoneScope: "zone_param", AuthRequired: false, Mutates: true},
	"issues":      {Surface: "cli", ID: "issues", ZoneScope: "zone_param", AuthRequired: false, Mutates: false},
	"release":     {Surface: "cli", ID: "release", ZoneScope: "zone_param", AuthRequired: false, Mutates: true},
	"releases":    {Surface: "cli", ID: "releases", ZoneScope: "zone_param", AuthRequired: false, Mutates: false},
	"sync":        {Surface: "cli", ID: "sync", ZoneScope: "zone_param", AuthRequired: false, Mutates: true},
	"connector":   {Surface: "cli", ID: "connector", ZoneScope: "zone_param", AuthRequired: false, Mutates: true},
	"doc":         {Surface: "cli", ID: "doc", ZoneScope: "zone_param", AuthRequired: false, Mutates: true},
	"usage":       {Surface: "cli", ID: "usage", ZoneScope: "zone_param", AuthRequired: false, Mutates: false},
	"declass":     {Surface: "cli", ID: "declass", ZoneScope: "secure_only", AuthRequired: false, Mutates: true},
	"decide":      {Surface: "cli", ID: "decide", ZoneScope: "secure_only", AuthRequired: false, Mutates: true},
	"a2a":         {Surface: "cli", ID: "a2a", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"-v":          {Surface: "cli", ID: "-v", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"--version":   {Surface: "cli", ID: "--version", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"version":     {Surface: "cli", ID: "version", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"-h":          {Surface: "cli", ID: "-h", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"--help":      {Surface: "cli", ID: "--help", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"help":        {Surface: "cli", ID: "help", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
}
