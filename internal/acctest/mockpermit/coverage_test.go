package mockpermit

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	permit "github.com/permitio/permit-golang/v2"
	"golang.org/x/tools/go/packages"
)

// routeSets are the route sets the package exports, by name.
// TestRouteSetsAreListed checks this list against the package source, so the
// coverage tests below see every set.
var routeSets = map[string]Routes{
	"APIKeys":                  APIKeys,
	"ConditionSetRules":        ConditionSetRules,
	"ConditionSets":            ConditionSets,
	"ElementsConfigs":          ElementsConfigs,
	"EmailTemplates":           EmailTemplates,
	"EmailConfigurations":      EmailConfigurations,
	"Environments":             Environments,
	"GroupMembers":             GroupMembers,
	"GroupNesting":             GroupNesting,
	"GroupRoles":               GroupRoles,
	"Groups":                   Groups,
	"ImplicitGrants":           ImplicitGrants,
	"PolicyRepos":              PolicyRepos,
	"Projects":                 Projects,
	"ProxyConfigs":             ProxyConfigs,
	"RelationshipTuples":       RelationshipTuples,
	"ResourceActionGroups":     ResourceActionGroups,
	"ResourceAttributes":       ResourceAttributes,
	"ResourceInstances":        ResourceInstances,
	"ResourceRelations":        ResourceRelations,
	"ResourceRoles":            ResourceRoles,
	"Resources":                Resources,
	"RoleAssignments":          RoleAssignments,
	"RoleDerivationConditions": RoleDerivationConditions,
	"Roles":                    Roles,
	"ScopeLookups":             ScopeLookups,
	"TenantAttributes":         TenantAttributes,
	"TenantList":               TenantList,
	"Tenants":                  Tenants,
	"Users":                    Users,
}

// providerDir is the provider's source, relative to this package.
const providerDir = "../../provider"

// scopeCall is the provider's API key scope request, which it sends itself through
// apiclient. It is a call site in internal/provider, named after scopePackage.
const scopeCall = scopePackage + ".resolveAPIKeyScope" + httpSuffix

// releasedOnly are the operations that the provider no longer calls but the
// release the provider's upgrade test starts from does, so that test serves their
// routes. That release's permitio_group_resource_instance_role_assignment reads the
// project and environment IDs from the tenant list.
var releasedOnly = map[string]bool{"Tenants.List": true}

func TestRouteSetsAreListed(t *testing.T) {
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("listing the package source: %v", err)
	}
	fset := token.NewFileSet()
	var exported []string
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, source, nil, 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", source, err)
		}
		exported = append(exported, exportedRouteSets(file)...)
	}
	if len(exported) == 0 {
		t.Fatalf("found no exported route sets in %q", sources)
	}
	slices.Sort(exported)
	if listed := slices.Sorted(maps.Keys(routeSets)); !slices.Equal(listed, exported) {
		t.Errorf("routeSets lists %q, but the package exports the route sets %q", listed, exported)
	}
}

// exportedRouteSets returns the names of the exported package variables in file
// that are declared as Routes or set to a Routes literal.
func exportedRouteSets(file *ast.File) []string {
	isRoutes := func(expr ast.Expr) bool {
		ident, ok := expr.(*ast.Ident)
		return ok && ident.Name == "Routes"
	}
	var names []string
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range value.Names {
				literal := false
				if i < len(value.Values) {
					composite, ok := value.Values[i].(*ast.CompositeLit)
					literal = ok && isRoutes(composite.Type)
				}
				if name.IsExported() && (isRoutes(value.Type) || literal) {
					names = append(names, name.Name)
				}
			}
		}
	}
	return names
}

// TestRoutesMatchTheSDK checks that each route's pattern is the method and path
// where the SDK sends the route's operation. It reads the operation's route from
// the SDK's operation map and operation registry, the same offline, SDK-maintained
// source that apicoverage trusts, so it does not have to send a request, which a v2
// service method may refuse to do with placeholder arguments. Because that route is
// the SDK's own operation registry and map, not the result of a sent request, the
// check that it is the real wire behaviour rests on the SDK's own tests and on the
// provider's acceptance tests, not on this one. A route for a request the provider
// builds itself is checked by CheckHTTPRoutes in the tests of the provider package
// that builds it instead, which TestProviderCallSitesHaveRoutes requires.
func TestRoutesMatchTheSDK(t *testing.T) {
	sdk := loadSDK(t)
	sdkRoutes := 0
	for _, setName := range slices.Sorted(maps.Keys(routeSets)) {
		for _, rt := range routeSets[setName] {
			if strings.HasSuffix(rt.operation, httpSuffix) {
				continue
			}
			sdkRoutes++
			t.Run(rt.operation, func(t *testing.T) {
				want, err := sdk.routeOf(rt.operation)
				if err != nil {
					t.Fatalf("route %q for %q: %v", rt.pattern, rt.operation, err)
				}
				if patternKey(rt.pattern) != want.key() {
					t.Errorf("mockpermit serves %q on %s, but the SDK sends it to %s",
						rt.operation, rt.pattern, want)
				}
			})
		}
	}
	if sdkRoutes == 0 {
		t.Errorf("found no SDK routes in the route sets %q", slices.Sorted(maps.Keys(routeSets)))
	}
}

// TestRoutesWithOnePatternShareAHandler checks that routes the fake serves once,
// because they have the same pattern, are also served the same way.
func TestRoutesWithOnePatternShareAHandler(t *testing.T) {
	handlers := map[string]uintptr{}
	shared := 0
	for _, setName := range slices.Sorted(maps.Keys(routeSets)) {
		for _, rt := range routeSets[setName] {
			handler := reflect.ValueOf(rt.handle).Pointer()
			first, seen := handlers[rt.pattern]
			switch {
			case !seen:
				handlers[rt.pattern] = handler
			case first != handler:
				t.Errorf("%s route %q for %s has another handler than an earlier route with "+
					"the same pattern", setName, rt.pattern, rt.operation)
			default:
				shared++
			}
		}
	}
	if shared == 0 {
		t.Errorf("found no routes that share a pattern; the check has nothing to check")
	}
}

// apiRoute is an HTTP method and a path template, as the SDK's registry holds it.
type apiRoute struct{ method, path string }

func (r apiRoute) String() string { return r.method + " " + r.path }

// pathParameter matches a path template parameter.
var pathParameter = regexp.MustCompile(`\{[^}]*\}`)

// key identifies a route with its parameter names left out, since the SDK and
// mockpermit may name the same parameter differently.
func (r apiRoute) key() string {
	return r.method + " " + pathParameter.ReplaceAllString(r.path, "{}")
}

// patternKey is the key of a route written as an http.ServeMux pattern, "METHOD
// /path".
func patternKey(pattern string) string {
	method, path, _ := strings.Cut(pattern, " ")
	return method + " " + pathParameter.ReplaceAllString(path, "{}")
}

// sdkIndex is what the coverage tests read from the SDK: the route of each
// operation, the operations each service method sends, and the client field that
// holds each service, by its own name.
type sdkIndex struct {
	// ops maps an operation ID to its route.
	ops map[string]apiRoute
	// methodOps maps a service method, as the operation map writes it,
	// TypeName.Method, to the IDs of the operations it sends.
	methodOps map[string][]string
	// fieldTypes maps a client field, such as Tenants, to the service type it holds,
	// such as TenantsService.
	fieldTypes map[string]string
}

// routeOf returns the route the SDK sends an operation written <field>.<method> to:
// the field's service type, then the operation the map gives that method, then the
// registry's route for it. It fails when the SDK has no such service, when the map
// does not list the method, when the method sends other than one operation, or when
// the registry does not hold it.
func (s *sdkIndex) routeOf(operation string) (apiRoute, error) {
	field, method, ok := strings.Cut(operation, ".")
	if !ok {
		return apiRoute{}, fmt.Errorf("%q is not written Service.Method", operation)
	}
	serviceType, ok := s.fieldTypes[field]
	if !ok {
		return apiRoute{}, fmt.Errorf("the SDK client has no service %q", field)
	}
	operations, ok := s.methodOps[serviceType+"."+method]
	if !ok {
		return apiRoute{}, fmt.Errorf("the SDK's operation map does not list %s.%s, so %q names "+
			"no request", serviceType, method, operation)
	}
	if len(operations) != 1 {
		return apiRoute{}, fmt.Errorf("%q sends %d operations %v, so one route cannot name it",
			operation, len(operations), operations)
	}
	r, ok := s.ops[operations[0]]
	if !ok {
		return apiRoute{}, fmt.Errorf("the SDK's operation registry has no operation %q",
			operations[0])
	}
	return r, nil
}

// sdkRestPath is the SDK's operation registry, read from source for each operation's
// method and route. It is internal to the SDK, so it is loaded, not imported.
const sdkRestPath = "github.com/permitio/permit-golang/v2/internal/rest"

// operationMapFile is the SDK's method-to-operations map, under its module.
const operationMapFile = "testdata/operation-map.json"

// loadSDK reads the SDK's operation registry and operation map, and reflects over
// its client, as apicoverage does, so the coverage tests can place each operation
// without sending a request.
func loadSDK(t *testing.T) *sdkIndex {
	t.Helper()
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax |
			packages.NeedTypes | packages.NeedTypesInfo,
	}
	pkgs, err := packages.Load(cfg, sdkRestPath)
	if err != nil {
		t.Fatalf("loading the SDK's %s: %v", sdkRestPath, err)
	}
	var rest *packages.Package
	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			t.Fatalf("loading %s: %v", pkg.PkgPath, pkg.Errors)
		}
		if pkg.PkgPath == sdkRestPath {
			rest = pkg
		}
	}
	if rest == nil || len(rest.GoFiles) == 0 {
		t.Fatalf("the SDK's %s did not load", sdkRestPath)
	}
	ops := readRegistry(t, rest)
	// rest is at <module>/internal/rest; the operation map is under <module>.
	moduleDir := filepath.Dir(filepath.Dir(filepath.Dir(rest.GoFiles[0])))
	return &sdkIndex{ops: ops, methodOps: readOperationMap(t, moduleDir), fieldTypes: serviceFields()}
}

// readRegistry reads the Op literals of the SDK registry's defaultOps slice into an
// operation ID to route map.
func readRegistry(t *testing.T, pkg *packages.Package) map[string]apiRoute {
	t.Helper()
	str := func(expr ast.Expr) string {
		if expr == nil {
			return ""
		}
		if value := pkg.TypesInfo.Types[expr].Value; value != nil &&
			value.Kind() == constant.String {
			return constant.StringVal(value)
		}
		return ""
	}
	ops := map[string]apiRoute{}
	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for _, expr := range value.Values {
					slice, ok := expr.(*ast.CompositeLit)
					if !ok {
						continue
					}
					for _, element := range slice.Elts {
						readOp(element, str, ops)
					}
				}
			}
		}
	}
	if len(ops) == 0 {
		t.Fatalf("read no operations from the SDK's %s; it no longer declares its operations "+
			"as a slice of Op literals", sdkRestPath)
	}
	return ops
}

// readOp reads one Op literal into ops, keyed by its ID.
func readOp(element ast.Expr, str func(ast.Expr) string, ops map[string]apiRoute) {
	lit, ok := element.(*ast.CompositeLit)
	if !ok {
		return
	}
	var id string
	var r apiRoute
	for _, field := range lit.Elts {
		keyed, ok := field.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := keyed.Key.(*ast.Ident)
		if !ok {
			continue
		}
		switch key.Name {
		case "ID":
			id = str(keyed.Value)
		case "Method":
			r.method = str(keyed.Value)
		case "Route":
			r.path = str(keyed.Value)
		}
	}
	if id != "" && r.method != "" && strings.HasPrefix(r.path, "/") {
		ops[id] = r
	}
}

// readOperationMap reads the SDK's method-to-operations map from the file beside its
// module.
func readOperationMap(t *testing.T, moduleDir string) map[string][]string {
	t.Helper()
	path := filepath.Join(moduleDir, operationMapFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the SDK's operation map %s: %v; the SDK no longer ships it beside its "+
			"module", path, err)
	}
	var file struct {
		Methods map[string][]string `json:"methods"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parsing the SDK's operation map %s: %v", path, err)
	}
	if len(file.Methods) == 0 {
		t.Fatalf("the SDK's operation map %s has no methods", path)
	}
	return file.Methods
}

// serviceFields maps each client field that holds a service, such as Tenants, to
// the service type it holds, such as TenantsService, by reflecting over the SDK
// client.
func serviceFields() map[string]string {
	fields := map[string]string{}
	client := reflect.TypeFor[permit.Client]()
	for i := range client.NumField() {
		field := client.Field(i)
		if field.Type.Kind() != reflect.Pointer {
			continue
		}
		if service := field.Type.Elem(); strings.HasSuffix(service.Name(), "Service") {
			fields[field.Name] = service.Name()
		}
	}
	return fields
}

// callSite is a place in the provider's source that sends a request to the API.
type callSite struct {
	position string
	// pkg is the directory of the file, relative to the provider's source, or
	// provider for the provider's source itself.
	pkg string
	// operation is <field>.<method> for a call of the SDK client's service, where
	// field is the client field that holds the service, or "<pkg>.<function> (HTTP)"
	// for a request the provider builds itself.
	operation string
}

// TestProviderCallSitesHaveRoutes finds every call site in the provider's source
// that sends a request to the API, through the SDK or directly, and checks the
// route table against them. Every call site must have a route, and the tests of
// every package with a call site must start this mock. Every route must be for a
// call the provider makes, or else for an operation in releasedOnly, and the tests
// of the package that builds a request itself must check its routes with
// CheckHTTPRoutes. The test logs how many call sites and operations the routes
// cover.
func TestProviderCallSitesHaveRoutes(t *testing.T) {
	sites, tests := walkProvider(t)
	if len(sites) == 0 {
		t.Fatalf("found no call sites under %s", providerDir)
	}
	served := map[string]bool{}
	for _, set := range routeSets {
		for _, rt := range set {
			served[rt.operation] = true
		}
	}
	// The provider reads the API key scope itself, through apiclient, before any
	// object. mockpermit serves that request to every test without a route of its
	// own, so no route set holds it, as CheckHTTPRoutes could not verify the scope
	// route anyway.
	served[scopeCall] = true

	called := map[string]bool{}
	untested := map[string]bool{}
	coveredSites := 0
	for _, site := range sites {
		called[site.operation] = true
		if served[site.operation] {
			coveredSites++
		} else {
			t.Errorf("%s: %s has no route in mockpermit", site.position, site.operation)
		}
		if !tests.startMock[site.pkg] {
			untested[site.pkg] = true
		}
	}
	for _, pkg := range slices.Sorted(maps.Keys(untested)) {
		t.Errorf("%s calls the API, but none of its tests start mockpermit", pkg)
	}
	for _, operation := range slices.Sorted(maps.Keys(releasedOnly)) {
		if !served[operation] {
			t.Errorf("releasedOnly lists %q, which no route serves", operation)
		}
	}
	for _, setName := range slices.Sorted(maps.Keys(routeSets)) {
		for _, rt := range routeSets[setName] {
			switch {
			case !called[rt.operation] && !releasedOnly[rt.operation]:
				t.Errorf("%s route %q is for %q, which the provider never calls",
					setName, rt.pattern, rt.operation)
			case called[rt.operation] && releasedOnly[rt.operation]:
				t.Errorf("%s route %q is for %q, which the provider calls, so releasedOnly "+
					"must not list it", setName, rt.pattern, rt.operation)
			}
			pkg, _, _ := strings.Cut(rt.operation, ".")
			if strings.HasSuffix(rt.operation, httpSuffix) && !tests.checkHTTPRoutes[pkg] {
				t.Errorf("%s route %q is for %q, but none of the tests of %s check it with "+
					"mockpermit.CheckHTTPRoutes", setName, rt.pattern, rt.operation, pkg)
			}
		}
	}

	t.Logf("mockpermit has routes for %d of %d provider call sites (%d%%), of %d operations",
		coveredSites, len(sites), coveredSites*100/len(sites), len(called))
}

// providerTests are the provider packages whose tests call mockpermit functions.
type providerTests struct {
	// startMock has the packages whose tests call New.
	startMock map[string]bool
	// checkHTTPRoutes has the packages whose tests call CheckHTTPRoutes.
	checkHTTPRoutes map[string]bool
}

// walkProvider parses the provider's source and returns its call sites and the
// packages whose tests start this mock or check HTTP routes with it. It fails the
// test on any use of an SDK service it cannot attribute to an operation.
func walkProvider(t *testing.T) ([]callSite, providerTests) {
	t.Helper()
	fields := map[string]bool{}
	for field := range loadSDK(t).fieldTypes {
		fields[field] = true
	}
	fset := token.NewFileSet()
	var sites []callSite
	tests := providerTests{startMock: map[string]bool{}, checkHTTPRoutes: map[string]bool{}}
	err := filepath.WalkDir(providerDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// apiclient's requests are counted where the provider calls it.
		if entry.IsDir() && (entry.Name() == "testdata" ||
			path == filepath.Join(providerDir, apiClientDir)) {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		pkg, err := filepath.Rel(providerDir, filepath.Dir(path))
		if err != nil {
			return err
		}
		// The operations of the requests that internal/provider builds itself start
		// with its package name.
		if pkg == "." {
			pkg = scopePackage
		}
		if strings.HasSuffix(path, "_test.go") {
			if callsMock(file, "New") {
				tests.startMock[pkg] = true
			}
			if callsMock(file, "CheckHTTPRoutes") {
				tests.checkHTTPRoutes[pkg] = true
			}
			return nil
		}
		fileSites, unattributed := callSites(fset, file, pkg, fields)
		sites = append(sites, fileSites...)
		for _, position := range unattributed {
			t.Errorf("%s: a use of an SDK client service that is not a call written "+
				"x.client.Service.Method(...); teach callSites to read it", position)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", providerDir, err)
	}
	return sites, tests
}

// callSites returns the call sites in file: calls written x.client.Service.Method,
// where Service is a field that holds an SDK service, and calls of the net/http
// functions that build or send a request and of the apiclient functions that send
// one, named after the function they are in ("init" outside a function). It also
// returns the positions of the service fields file uses in any other way.
func callSites(fset *token.FileSet, file *ast.File, pkg string,
	serviceFields map[string]bool,
) ([]callSite, []string) {
	var sites []callSite
	attributed := map[*ast.SelectorExpr]bool{}
	for _, decl := range file.Decls {
		function := "init"
		if fn, ok := decl.(*ast.FuncDecl); ok {
			function = fn.Name.Name
		}
		ast.Inspect(decl, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			site := callSite{position: fset.Position(call.Pos()).String(), pkg: pkg}
			if service, operation, ok := sdkOperation(call, serviceFields); ok {
				attributed[service] = true
				site.operation = operation
				sites = append(sites, site)
			} else if isHTTPRequest(call) || isAPIClientRequest(call) {
				site.operation = pkg + "." + function + " (HTTP)"
				sites = append(sites, site)
			}
			return true
		})
	}
	var unattributed []string
	ast.Inspect(file, func(node ast.Node) bool {
		selector, ok := node.(*ast.SelectorExpr)
		if ok && serviceField(selector, serviceFields) && !attributed[selector] {
			unattributed = append(unattributed, fset.Position(selector.Pos()).String())
		}
		return true
	})
	return sites, unattributed
}

// sdkOperation returns the <field>.<method> of a call written
// x.client.<field>.<method>(...), where field holds an SDK service, and the
// x.client.<field> selector.
func sdkOperation(call *ast.CallExpr, serviceFields map[string]bool) (*ast.SelectorExpr,
	string, bool,
) {
	method, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return nil, "", false
	}
	service, ok := method.X.(*ast.SelectorExpr)
	if !ok || !serviceField(service, serviceFields) {
		return nil, "", false
	}
	return service, service.Sel.Name + "." + method.Sel.Name, true
}

// serviceField reports whether selector reads a field that holds an SDK service
// from the client, written x.client.<field> with field an SDK service field.
func serviceField(selector *ast.SelectorExpr, serviceFields map[string]bool) bool {
	if !serviceFields[selector.Sel.Name] {
		return false
	}
	holder, ok := selector.X.(*ast.SelectorExpr)
	return ok && (holder.Sel.Name == "client" || holder.Sel.Name == "Client")
}

// isHTTPRequest reports whether call is a net/http function that builds or sends
// a request.
func isHTTPRequest(call *ast.CallExpr) bool {
	function, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := function.X.(*ast.Ident)
	return ok && pkg.Name == "http" && slices.Contains(
		[]string{"NewRequest", "NewRequestWithContext", "Get", "Head", "Post", "PostForm"},
		function.Sel.Name)
}

// apiClientDir is the directory, under the provider's source, of the package that
// sends the requests the provider builds itself.
const apiClientDir = "apiclient"

// isAPIClientRequest reports whether call sends a request through apiclient: a call
// of apiclient.WalkPages, with or without type arguments, or of a method Do with
// the five arguments of apiclient.Client.Do (net/http's Client.Do takes one). The
// walk reads no types, so it tells Client.Do by its arguments.
func isAPIClientRequest(call *ast.CallExpr) bool {
	fun := call.Fun
	switch indexed := fun.(type) {
	case *ast.IndexExpr:
		fun = indexed.X
	case *ast.IndexListExpr:
		fun = indexed.X
	}
	function, ok := fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if pkg, ok := function.X.(*ast.Ident); ok && pkg.Name == apiClientDir {
		return function.Sel.Name == "WalkPages"
	}
	return function.Sel.Name == "Do" && len(call.Args) == 5
}

// callsMock reports whether file calls the mockpermit function with this name.
func callsMock(file *ast.File, name string) bool {
	found := false
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return !found
		}
		function, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return !found
		}
		pkg, ok := function.X.(*ast.Ident)
		if ok && pkg.Name == "mockpermit" && function.Sel.Name == name {
			found = true
		}
		return !found
	})
	return found
}

// TestCallSites checks how the walk reads a source file: which calls it counts,
// what it names them, and which uses of a service field it reports as unattributed.
func TestCallSites(t *testing.T) {
	const source = `package sample

func (c *client) read(ctx context.Context, key string) {
	c.client.Resources.Get(ctx, key)
	service := c.client.Roles
	service.Get(ctx, key)
	c.client.Check(user, action, resource)
}

func send(ctx context.Context) {
	http.NewRequestWithContext(ctx, "POST", "u", nil)
	http.Get("u")
	other.NewRequest("GET", "u", nil)
}

func list(ctx context.Context) {
	c.api.Do(ctx, "GET", "u", nil, &out)
	apiclient.WalkPages(ctx, c.api, list, visit)
	apiclient.WalkPages[item](ctx, c.api, list, visit)
	c.httpClient.Do(req)
	apiclient.New(config)
}

var request, _ = http.NewRequest("GET", "u", nil)
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "sample.go", source, 0)
	if err != nil {
		t.Fatalf("parsing the sample: %v", err)
	}

	sites, unattributed := callSites(fset, file, "sample",
		map[string]bool{"Resources": true, "Roles": true})

	var got []string
	for _, site := range sites {
		got = append(got, site.position+" "+site.pkg+" "+site.operation)
	}
	want := []string{
		"sample.go:4:2 sample Resources.Get",
		"sample.go:11:2 sample sample.send (HTTP)",
		"sample.go:12:2 sample sample.send (HTTP)",
		"sample.go:17:2 sample sample.list (HTTP)",
		"sample.go:18:2 sample sample.list (HTTP)",
		"sample.go:19:2 sample sample.list (HTTP)",
		"sample.go:24:18 sample sample.init (HTTP)",
	}
	if !slices.Equal(got, want) {
		t.Errorf("call sites = %q, want %q", got, want)
	}
	if want := []string{"sample.go:5:13"}; !slices.Equal(unattributed, want) {
		t.Errorf("unattributed service uses = %q, want %q", unattributed, want)
	}
}

func TestCallsMock(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		function string
		want     bool
	}{
		{
			name: "starts the mock", body: `m := mockpermit.New(t, mockpermit.Tenants)`,
			function: "New", want: true,
		},
		{name: "uses the mock package only", body: `id := mockpermit.ObjectID(1)`, function: "New"},
		{name: "starts another package's New", body: `m := other.New(t)`, function: "New"},
		{
			name: "checks HTTP routes", body: `mockpermit.CheckHTTPRoutes(t, set, calls)`,
			function: "CheckHTTPRoutes", want: true,
		},
		{
			name: "starts the mock without checking HTTP routes", body: `mockpermit.New(t)`,
			function: "CheckHTTPRoutes",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := "package sample_test\n\nfunc TestSample(t *testing.T) {\n\t" +
				tt.body + "\n}\n"
			file, err := parser.ParseFile(token.NewFileSet(), "sample_test.go", source, 0)
			if err != nil {
				t.Fatalf("parsing the sample: %v", err)
			}
			if got := callsMock(file, tt.function); got != tt.want {
				t.Errorf("callsMock(%q) = %v, want %v", tt.function, got, tt.want)
			}
		})
	}
}
