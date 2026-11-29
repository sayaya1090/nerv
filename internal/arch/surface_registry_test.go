package arch_test

// SurfaceSpec declares the mandatory security metadata for every HTTP endpoint and CLI subcommand.
// Adding a new HTTP route or CLI subcommand without registering its Zone, AuthRequired, and Mutates
// properties here immediately fails `TestSurfaceRegistryCompletenessAndAuthInvariants`.
type SurfaceSpec struct {
	Surface      string // "http" | "cli"
	ID           string // e.g. "GET /api/inbox" or "decide"
	ZoneScope    string // "secure_only" | "open_only" | "zone_param" | "local_operator"
	AuthRequired bool   // MUST be true for every /api/* HTTP route!
	Mutates      bool
}

var RegisteredHTTPsurfaces = map[string]SurfaceSpec{
	"GET /api/menus":                                          {Surface: "http", ID: "GET /api/menus", ZoneScope: "zone_param", AuthRequired: true, Mutates: false},
	"GET /api/inbox":                                          {Surface: "http", ID: "GET /api/inbox", ZoneScope: "secure_only", AuthRequired: true, Mutates: false},
	"POST /api/decisions/ask":                                 {Surface: "http", ID: "POST /api/decisions/ask", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/decisions/evidence":                            {Surface: "http", ID: "POST /api/decisions/evidence", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/decisions/resolve":                             {Surface: "http", ID: "POST /api/decisions/resolve", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"GET /api/cases":                                          {Surface: "http", ID: "GET /api/cases", ZoneScope: "zone_param", AuthRequired: true, Mutates: false},
	"POST /api/cases":                                         {Surface: "http", ID: "POST /api/cases", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/cases/{caseID}/investigate":                    {Surface: "http", ID: "POST /api/cases/{caseID}/investigate", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/cases/{caseID}/pact/submit":                    {Surface: "http", ID: "POST /api/cases/{caseID}/pact/submit", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/cases/{caseID}/pact/ratify":                    {Surface: "http", ID: "POST /api/cases/{caseID}/pact/ratify", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/cases/{caseID}/run":                            {Surface: "http", ID: "POST /api/cases/{caseID}/run", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/cases/{caseID}/steer":                          {Surface: "http", ID: "POST /api/cases/{caseID}/steer", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/cases/{caseID}/docs":                           {Surface: "http", ID: "POST /api/cases/{caseID}/docs", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/cases/{caseID}/retro":                          {Surface: "http", ID: "POST /api/cases/{caseID}/retro", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/issues/triage":                                 {Surface: "http", ID: "POST /api/issues/triage", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/issues/{issueID}/close":                        {Surface: "http", ID: "POST /api/issues/{issueID}/close", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"GET /api/secure/hub":                                     {Surface: "http", ID: "GET /api/secure/hub", ZoneScope: "secure_only", AuthRequired: true, Mutates: false},
	"GET /api/open/hub":                                       {Surface: "http", ID: "GET /api/open/hub", ZoneScope: "open_only", AuthRequired: true, Mutates: false},
	"POST /api/declassify":                                    {Surface: "http", ID: "POST /api/declassify", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"GET /api/seats":                                          {Surface: "http", ID: "GET /api/seats", ZoneScope: "zone_param", AuthRequired: true, Mutates: false},
	"POST /api/seats":                                         {Surface: "http", ID: "POST /api/seats", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/seats/{seatID}/ask":                            {Surface: "http", ID: "POST /api/seats/{seatID}/ask", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/seats/{seatID}/switch":                         {Surface: "http", ID: "POST /api/seats/{seatID}/switch", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/seats/{seatID}/dream":                          {Surface: "http", ID: "POST /api/seats/{seatID}/dream", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"DELETE /api/seats/{seatID}/dossier/{entryID}":            {Surface: "http", ID: "DELETE /api/seats/{seatID}/dossier/{entryID}", ZoneScope: "zone_param", AuthRequired: true, Mutates: true},
	"GET /api/releases":                                       {Surface: "http", ID: "GET /api/releases", ZoneScope: "zone_param", AuthRequired: true, Mutates: false},
	"GET /api/releases/ci":                                    {Surface: "http", ID: "GET /api/releases/ci", ZoneScope: "zone_param", AuthRequired: true, Mutates: false},
	"POST /api/releases":                                      {Surface: "http", ID: "POST /api/releases", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/releases/{releaseID}/milestones/{milestoneID}": {Surface: "http", ID: "POST /api/releases/{releaseID}/milestones/{milestoneID}", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/releases/{releaseID}/request-deploy":           {Surface: "http", ID: "POST /api/releases/{releaseID}/request-deploy", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/releases/{releaseID}/request-waive":            {Surface: "http", ID: "POST /api/releases/{releaseID}/request-waive", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/releases/{releaseID}/deploy":                   {Surface: "http", ID: "POST /api/releases/{releaseID}/deploy", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/releases/{releaseID}/rollback":                 {Surface: "http", ID: "POST /api/releases/{releaseID}/rollback", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /api/releases/{releaseID}/docs":                     {Surface: "http", ID: "POST /api/releases/{releaseID}/docs", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"GET /api/connectors":                                     {Surface: "http", ID: "GET /api/connectors", ZoneScope: "zone_param", AuthRequired: true, Mutates: false},
	"POST /api/connectors/{name}/sync":                        {Surface: "http", ID: "POST /api/connectors/{name}/sync", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"POST /webhooks/{name}":                                   {Surface: "http", ID: "POST /webhooks/{name}", ZoneScope: "zone_param", AuthRequired: true, Mutates: true},
	"GET /api/telemetry/usage":                                {Surface: "http", ID: "GET /api/telemetry/usage", ZoneScope: "zone_param", AuthRequired: true, Mutates: false},
	"GET /api/agents":                                         {Surface: "http", ID: "GET /api/agents", ZoneScope: "zone_param", AuthRequired: true, Mutates: false},
	"POST /api/scheduler/run":                                 {Surface: "http", ID: "POST /api/scheduler/run", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"GET /api/settings":                                       {Surface: "http", ID: "GET /api/settings", ZoneScope: "zone_param", AuthRequired: true, Mutates: false},
	"POST /api/settings":                                      {Surface: "http", ID: "POST /api/settings", ZoneScope: "secure_only", AuthRequired: true, Mutates: true},
	"GET /api/doctor":                                         {Surface: "http", ID: "GET /api/doctor", ZoneScope: "secure_only", AuthRequired: true, Mutates: false},
	"POST /api/stream/ticket":                                 {Surface: "http", ID: "POST /api/stream/ticket", ZoneScope: "zone_param", AuthRequired: true, Mutates: true},
	"GET /api/stream":                                         {Surface: "http", ID: "GET /api/stream", ZoneScope: "zone_param", AuthRequired: true, Mutates: false},
	"/":                                                       {Surface: "http", ID: "/", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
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
	"-v":          {Surface: "cli", ID: "-v", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"--version":   {Surface: "cli", ID: "--version", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"version":     {Surface: "cli", ID: "version", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"-h":          {Surface: "cli", ID: "-h", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"--help":      {Surface: "cli", ID: "--help", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
	"help":        {Surface: "cli", ID: "help", ZoneScope: "local_operator", AuthRequired: false, Mutates: false},
}
