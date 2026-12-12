package main

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	datasourceschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	tfprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	providerschema "github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	resourceschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/permitio/permit-golang/pkg/models"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/proxy_configs"
	"golang.org/x/tools/go/packages"
)

// TestGatherFacts walks the provider in this module and checks what it finds for a
// call of each kind: an SDK Api method, an operation of the SDK's generated
// client, and a request the provider builds itself.
func TestGatherFacts(t *testing.T) {
	f, err := gatherFacts("../../..")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.problems) > 0 {
		t.Errorf("problems: %q", f.problems)
	}
	if failed := factSentinels(f, defaultMinimums); len(failed) > 0 {
		t.Errorf("sentinels: %q", failed)
	}

	sites := map[string]callSite{}
	for _, site := range f.sites {
		sites[site.call] = site
	}
	tests := []struct {
		call   string
		pkg    string
		sdk    bool
		routes []route
	}{
		{
			call: "Tenants.Update", pkg: "tenants", sdk: true,
			routes: []route{{"PATCH", "/v2/facts/{proj_id}/{env_id}/tenants/{tenant_id}"}},
		},
		{
			call: "ProxyConfigs.Delete", pkg: "proxy_configs", sdk: true,
			routes: []route{
				{"DELETE", "/v2/facts/{proj_id}/{env_id}/proxy_configs/{proxy_config_id}"},
			},
		},
		{
			call: "APIKeysApiService.GetApiKeyScope", pkg: ".", sdk: true,
			routes: []route{{"GET", "/v2/api-key/scope"}},
		},
		{
			call: "proxy_configs.create (HTTP)", pkg: "proxy_configs",
			routes: []route{{"POST", "/v2/facts/{proj_id}/{env_id}/proxy_configs"}},
		},
		{
			call: "proxy_configs.get (HTTP)", pkg: "proxy_configs",
			routes: []route{
				{"GET", "/v2/facts/{proj_id}/{env_id}/proxy_configs/{proxy_config_id}"},
			},
		},
		{
			call: "provider.readProject (HTTP)", pkg: ".",
			routes: []route{{"GET", "/v2/projects/{project}"}},
		},
		{
			call: "proxy_configs.update (HTTP)", pkg: "proxy_configs",
			routes: []route{
				{"PATCH", "/v2/facts/{proj_id}/{env_id}/proxy_configs/{proxy_config_id}"},
			},
		},
	}
	for _, tt := range tests {
		site, ok := sites[tt.call]
		if !ok {
			t.Errorf("found no call site of %s", tt.call)
			continue
		}
		if site.pkg != tt.pkg || site.sdk != tt.sdk || !slices.Equal(site.routes, tt.routes) {
			t.Errorf("%s: package %s, SDK %v, routes %v; want %s, %v, %v", tt.call, site.pkg,
				site.sdk, site.routes, tt.pkg, tt.sdk, tt.routes)
		}
		if len(site.wire) == 0 {
			t.Errorf("%s: no offline wire route", tt.call)
		}
	}

	tenant := route{"GET", "/v2/facts/{proj_id}/{env_id}/tenants/{tenant_id}"}.key()
	wantTenant := []reflect.Type{reflect.TypeFor[*models.TenantRead]()}
	if got := f.models[tenant]; !slices.Equal(got, wantTenant) {
		t.Errorf("the tenant read decodes into %v, want %v", got, wantTenant)
	}
	proxyConfig := route{"GET", "/v2/facts/{proj_id}/{env_id}/proxy_configs/{proxy_config_id}"}
	wantProxyConfig := []reflect.Type{reflect.TypeFor[*proxy_configs.ProxyConfigRead]()}
	if got := f.models[proxyConfig.key()]; !slices.Equal(got, wantProxyConfig) {
		t.Errorf("the proxy config read decodes into %v, want the provider's %v", got,
			wantProxyConfig)
	}
	elementsCreate := route{"POST", "/v2/elements/{proj_id}/{env_id}/config"}
	if got := f.models[elementsCreate.key()]; len(got) > 0 {
		t.Errorf("the Elements config create decodes into %v, want no model", got)
	}
	if want := []string{"permitio_tenant"}; !slices.Equal(f.surfaces["tenants"], want) {
		t.Errorf("the tenants package registers %q, want %q", f.surfaces["tenants"], want)
	}
	if want := []string{"permitio_resource", "data.permitio_resource"}; !slices.Equal(
		f.surfaces["resources"], want) {
		t.Errorf("the resources package registers %q, want %q", f.surfaces["resources"], want)
	}
	for surface, attribute := range map[string]string{
		"provider":               "api_key",
		"permitio_resource":      "actions",
		"data.permitio_resource": "actions",
	} {
		if !slices.Contains(f.attributes[surface], attribute) {
			t.Errorf("the attributes of %s are %q, want %s among them", surface,
				f.attributes[surface], attribute)
		}
	}
}

// TestResponseModels checks that a request the provider builds itself has its
// answer decoded into the type providerModels gives its call, that calls that
// send one route each keep their own type, and that a listed call that goes
// through the SDK, or that no call site makes, is a finding.
func TestResponseModels(t *testing.T) {
	type sdkThing struct{}
	type providerThing struct{}
	type otherThing struct{}
	get := route{"GET", "/v2/things/{id}"}
	create := route{"POST", "/v2/things"}
	update := route{"PATCH", "/v2/things/{id}"}
	list := route{"GET", "/v2/things"}
	sdkType := reflect.TypeFor[*sdkThing]()
	providerType := reflect.TypeFor[*providerThing]()
	otherType := reflect.TypeFor[*otherThing]()
	sdkModels := map[string]reflect.Type{
		get.key(): sdkType, create.key(): sdkType, update.key(): sdkType, list.key(): sdkType,
	}
	sites := []callSite{
		{position: "things/client.go:10:2", call: "Things.Create", sdk: true,
			routes: []route{create}},
		{position: "things/client.go:20:2", call: "things.get (HTTP)", routes: []route{get}},
		{position: "things/client.go:30:2", call: "things.check (HTTP)", routes: []route{get}},
		{position: "things/client.go:40:2", call: "things.update (HTTP)",
			routes: []route{update}},
		{position: "things/client.go:50:2", call: "things.list (HTTP)", routes: []route{list}},
		{position: "things/client.go:60:2", call: "Things.List", sdk: true,
			routes: []route{list}},
		{position: "things/client.go:70:2", call: "things.other (HTTP)", routes: []route{list}},
	}

	models, problems := responseModels(sites, sdkModels, map[string]reflect.Type{
		"things.get (HTTP)":     providerType,
		"things.check (HTTP)":   nil,
		"things.update (HTTP)":  nil,
		"things.list (HTTP)":    providerType,
		"things.other (HTTP)":   otherType,
		"Things.Create":         providerType,
		"things.removed (HTTP)": providerType,
	})

	for _, tt := range []struct {
		route route
		want  []reflect.Type
		why   string
	}{
		{get, []reflect.Type{providerType}, "a call that decodes nothing keeps the type of " +
			"another call of its route"},
		{create, []reflect.Type{sdkType}, "an SDK call decodes into the SDK's model"},
		{update, nil, "a call that decodes nothing replaces the SDK's model"},
		{list, []reflect.Type{providerType, sdkType, otherType}, "each call keeps its own " +
			"type, once"},
	} {
		if got := models[tt.route.key()]; !slices.Equal(got, tt.want) {
			t.Errorf("the models of %s = %v, want %v: %s", tt.route, got, tt.want, tt.why)
		}
	}
	want := []string{
		"things/client.go:10:2: providerModels lists Things.Create, which goes through the " +
			"SDK and decodes into the SDK's model",
		"providerModels lists things.removed (HTTP), which no call site of the provider " +
			"sends; remove it",
	}
	if !slices.Equal(problems, want) {
		t.Errorf("problems = %q, want %q", problems, want)
	}

	t.Run("a call that is not listed decodes into the SDK's model", func(t *testing.T) {
		models, problems := responseModels(sites[1:2], sdkModels, nil)
		if got := models[get.key()]; !slices.Equal(got, []reflect.Type{sdkType}) {
			t.Errorf("the models of %s = %v, want the SDK's %v", get, got, sdkType)
		}
		if len(problems) > 0 {
			t.Errorf("problems = %q, want none", problems)
		}
	})
}

// loadWalkTestdata loads testdata/walk, and the SDK's packages when withSDK is
// true.
func loadWalkTestdata(t *testing.T, withSDK bool) (*packages.Package, []*packages.Package) {
	t.Helper()
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax |
			packages.NeedTypes | packages.NeedTypesInfo,
		Dir: "testdata/walk",
	}
	patterns := []string{"."}
	if withSDK {
		patterns = append(patterns, sdkPackages)
	}
	pkgs, err := packages.Load(cfg, patterns...)
	if err != nil {
		t.Fatal(err)
	}
	var walked *packages.Package
	var sdk []*packages.Package
	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			t.Fatalf("loading %s: %v", pkg.PkgPath, pkg.Errors)
		}
		if strings.HasPrefix(pkg.PkgPath, sdkModule+"/") {
			sdk = append(sdk, pkg)
		} else {
			walked = pkg
		}
	}
	if walked == nil || withSDK != (len(sdk) > 0) {
		t.Fatalf("loaded %d packages, %d of the SDK", len(pkgs), len(sdk))
	}
	return walked, sdk
}

// TestWalkPackage walks testdata/walk with a resolver that knows no SDK source, so
// no SDK call but an operation of the generated client can be followed to the
// requests it sends.
func TestWalkPackage(t *testing.T) {
	pkg, _ := loadWalkTestdata(t, false)
	scope := route{"GET", "/v2/api-key/scope"}
	clientRoutes := map[string]route{"APIKeysApiService.GetApiKeyScope": scope}

	sites, problems := walkPackage(pkg, ".", newSDKResolver(nil), clientRoutes)

	noSource := ", so the requests it sends cannot be told"
	want := []string{
		"testdata/walk/walk.go:23:12: found no request that Tenants.Get sends in the SDK's source",
		"testdata/walk/walk.go:37:12: apicoverage did not load the source of " +
			"permit.Client.SyncUser" + noSource,
		"testdata/walk/walk.go:42:12: permit.PermitInterface.SyncUser is called through an " +
			"interface" + noSource,
		"testdata/walk/walk.go:47:9: apicoverage did not load the source of " +
			"permit.Client.Check" + noSource,
		"testdata/walk/walk.go:56:12: apicoverage did not load the source of " +
			"config.PermitContextFactory" + noSource,
		"testdata/walk/walk.go:28:20: Delete is used but not called directly, so its requests " +
			"cannot be told",
		"testdata/walk/walk.go:71:9: Do is used but not called directly, so its requests " +
			"cannot be told",
	}
	if !slices.Equal(problems, want) {
		t.Errorf("problems = %q, want %q", problems, want)
	}
	if len(sites) != 4 || !strings.HasSuffix(sites[0].call, "/walk.send (HTTP)") ||
		sites[0].sdk || sites[1].call != "APIKeysApiService.GetApiKeyScope" ||
		!slices.Equal(sites[1].routes, []route{scope}) ||
		!strings.HasSuffix(sites[2].call, "/walk.listThings (HTTP)") ||
		sites[3].call != sites[2].call || sites[2].sdk || sites[3].sdk {
		t.Errorf("sites = %+v, want the net/http request in send, the scope operation, "+
			"once for the operation and its request's Execute, and the two requests "+
			"listThings sends through apiclient", sites)
	}
}

// TestWalkPackageWithSDK walks testdata/walk with the SDK's source, so each SDK
// call is followed through it to the requests it sends, leaving out the API key
// scope request the SDK sends to load a client's context lazily.
func TestWalkPackageWithSDK(t *testing.T) {
	pkg, sdk := loadWalkTestdata(t, true)
	var client *packages.Package
	for _, p := range sdk {
		if p.PkgPath == sdkClientPath {
			client = p
		}
	}
	clientRoutes, err := indexClient(client)
	if err != nil {
		t.Fatal(err)
	}
	resolver := newSDKResolver(sdk)
	if err := resolver.knowsLazyContextLoad(); err != nil {
		t.Error(err)
	}

	sites, problems := walkPackage(pkg, ".", resolver, clientRoutes)

	want := []string{
		"testdata/walk/walk.go:42:12: permit.PermitInterface.SyncUser is called through an " +
			"interface, so the requests it sends cannot be told",
		"testdata/walk/walk.go:47:9: permit.Client.Check sends requests of its own with " +
			"net/http, which are no operations of the SDK's generated client, so they cannot " +
			"be told",
		"testdata/walk/walk.go:28:20: Delete is used but not called directly, so its requests " +
			"cannot be told",
		"testdata/walk/walk.go:71:9: Do is used but not called directly, so its requests " +
			"cannot be told",
	}
	if !slices.Equal(problems, want) {
		t.Errorf("problems = %q, want %q", problems, want)
	}
	users := "/v2/facts/{proj_id}/{env_id}/users"
	scope := []route{{"GET", "/v2/api-key/scope"}}
	wantRoutes := map[string][]route{
		"Tenants.Get": {{"GET", "/v2/facts/{proj_id}/{env_id}/tenants/{tenant_id}"}},
		"permit.Client.SyncUser": {
			{"POST", users}, {"GET", users + "/{user_id}"}, {"PATCH", users + "/{user_id}"},
		},
		"APIKeysApiService.GetApiKeyScope": scope,
		"config.PermitContextFactory":      scope,
	}
	got := map[string][]route{}
	for _, site := range sites {
		if site.sdk {
			got[site.call] = site.routes
		}
	}
	if !reflect.DeepEqual(got, wantRoutes) || len(sites) != len(wantRoutes)+3 {
		t.Errorf("SDK call sites %v of %d sites, want %v, the net/http request and the "+
			"two apiclient requests", got, len(sites), wantRoutes)
	}
}

func TestKnowsLazyContextLoad(t *testing.T) {
	err := newSDKResolver(nil).knowsLazyContextLoad()
	if err == nil || !strings.Contains(err.Error(), "the SDK has no "+lazyContextLoad) {
		t.Errorf("error = %v, want one that names %s", err, lazyContextLoad)
	}
}

func TestAttachMockRoutes(t *testing.T) {
	scope := route{"GET", "/v2/api-key/scope"}
	thing := route{"GET", "/v2/things/{thing_id}"}
	sites := []callSite{
		{position: "a.go:1:1", call: "Things.Get", sdk: true,
			routes: []route{{"GET", "/v2/things/{id}"}}},
		{position: "a.go:2:1", call: "Things.List", sdk: true,
			routes: []route{{"GET", "/v2/things"}}},
		{position: "a.go:3:1", call: "things.send (HTTP)"},
		{position: "a.go:4:1", call: "things.other (HTTP)"},
		{position: "a.go:5:1", call: "APIKeysApiService.GetApiKeyScope", sdk: true,
			routes: []route{scope}},
		{position: "a.go:6:1", call: "ThingsApiService.DeleteThing", sdk: true,
			routes: []route{thing}},
	}
	mockRoutes := map[string][]route{
		"Things.Get":         {thing},
		"Things.List":        {{"GET", "/v2/things/all"}},
		"things.send (HTTP)": {thing},
	}

	problems := attachMockRoutes(sites, mockRoutes, scope)

	want := []string{
		"a.go:2:1: mockpermit serves Things.List on GET /v2/things/all, but the SDK's source " +
			"sends GET /v2/things",
		"a.go:4:1: mockpermit has no route for things.other (HTTP), so the request it sends " +
			"is unknown",
		"a.go:6:1: mockpermit has no route for ThingsApiService.DeleteThing, so the offline " +
			"tests cannot serve it; add one to its route table",
	}
	if !slices.Equal(problems, want) {
		t.Errorf("problems = %q, want %q", problems, want)
	}
	if !slices.Equal(sites[0].wire, []route{thing}) {
		t.Errorf("the SDK call's wire routes = %v, want %v", sites[0].wire, thing)
	}
	if !slices.Equal(sites[2].routes, []route{thing}) {
		t.Errorf("the HTTP call's routes = %v, want mockpermit's %v", sites[2].routes, thing)
	}
	if !slices.Equal(sites[4].wire, []route{scope}) {
		t.Errorf("the scope call's wire routes = %v, want %v", sites[4].wire, scope)
	}
}

// checkSource type-checks Go source that imports nothing as a package, as
// go/packages loads one.
func checkSource(t *testing.T, src string) *packages.Package {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "source.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	pkg, err := (&types.Config{}).Check(file.Name.Name, fset, []*ast.File{file}, info)
	if err != nil {
		t.Fatal(err)
	}
	return &packages.Package{Fset: fset, Syntax: []*ast.File{file}, Types: pkg, TypesInfo: info}
}

// mockSource declares a route table as mockpermit does.
const mockSource = `package mockpermit

type route struct {
	pattern, operation string
	handle             func()
}

type Routes []route

const scopePath = "/v2/api-key/scope"

const thingPattern = "/v2/things/{thing_id}"

func dynamic() string { return thingPattern }

var Things = Routes{
	{"GET " + thingPattern, "Things.Get", nil},
	{pattern: "DELETE " + thingPattern, operation: "Things.Delete"},
}
`

func TestReadMockRoutes(t *testing.T) {
	routes, scope, err := readMockRoutes(checkSource(t, mockSource))
	if err != nil {
		t.Fatal(err)
	}
	thing := "/v2/things/{thing_id}"
	want := map[string][]route{
		"Things.Get":    {{"GET", thing}},
		"Things.Delete": {{"DELETE", thing}},
	}
	if !reflect.DeepEqual(routes, want) {
		t.Errorf("routes = %v, want %v", routes, want)
	}
	if want := (route{"GET", "/v2/api-key/scope"}); scope != want {
		t.Errorf("scope = %v, want %v", scope, want)
	}

	tests := []struct {
		name, source, want string
	}{
		{
			name:   "no Routes type",
			source: strings.ReplaceAll(mockSource, "Routes", "Table"),
			want:   "mockpermit declares no Routes type",
		},
		{
			name:   "no scopePath constant",
			source: strings.Replace(mockSource, "const scopePath", "var scopePath", 1),
			want:   "mockpermit declares no scopePath string constant",
		},
		{
			name: "a scopePath constant that is not a string",
			source: strings.Replace(mockSource, `const scopePath = "/v2/api-key/scope"`,
				"const scopePath = 1", 1),
			want: "mockpermit declares no scopePath string constant",
		},
		{
			name:   "a Routes variable that is not a literal",
			source: mockSource + "\nvar Others = make(Routes, 0)\n",
			want:   "mockpermit.Others is not a Routes literal",
		},
		{
			name: "a route that is not a literal",
			source: mockSource + "\nvar one = route{\"GET /x\", \"X.Get\", nil}\n" +
				"\nvar Others = Routes{one}\n",
			want: "mockpermit.Others: a route is not a {pattern, operation, handler} literal",
		},
		{
			name: "a pattern that is not a constant",
			source: strings.Replace(mockSource, `{"GET " + thingPattern,`,
				`{"GET " + dynamic(),`, 1),
			want: `mockpermit.Things: "GET " + dynamic() is not a string constant`,
		},
		{
			name:   "an operation that is not a constant",
			source: strings.Replace(mockSource, `"Things.Get",`, `dynamic(),`, 1),
			want:   "mockpermit.Things: dynamic() is not a string constant",
		},
		{
			name: "a pattern without a method",
			source: strings.Replace(mockSource, `{"GET " + thingPattern,`,
				`{"GET" + thingPattern,`, 1),
			want: `mockpermit.Things: "GET/v2/things/{thing_id}" is not written METHOD /path`,
		},
		{
			name: "no routes",
			source: mockSource[:strings.Index(mockSource, "var Things")] +
				"var Things = Routes{}\n",
			want: "read no routes from mockpermit",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := readMockRoutes(checkSource(t, tt.source))
			if err == nil || err.Error() != tt.want {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

// clientSource declares an operation as the SDK's generated client does.
const clientSource = `package openapi

type ThingsApiService struct{}

type ApiGetThingRequest struct {
	ApiService *ThingsApiService
}

func dynamic() string { return "GET" }

func (a *ThingsApiService) GetThing() ApiGetThingRequest {
	return ApiGetThingRequest{ApiService: a}
}

func (a *ThingsApiService) GetThingExecute(r ApiGetThingRequest) error {
	var (
		localVarHTTPMethod = "GET"
	)
	localBasePath := ""
	localVarPath := localBasePath + "/v2/things/{thing_id}"
	_, _ = localVarHTTPMethod, localVarPath
	return nil
}
`

func TestIndexClient(t *testing.T) {
	routes, err := indexClient(checkSource(t, clientSource))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]route{"ThingsApiService.GetThing": {"GET", "/v2/things/{thing_id}"}}
	if !reflect.DeepEqual(routes, want) {
		t.Errorf("routes = %v, want %v", routes, want)
	}

	for name, source := range map[string]string{
		"a method that is not a constant": strings.Replace(clientSource,
			`localVarHTTPMethod = "GET"`, "localVarHTTPMethod = dynamic()", 1),
		"a path that is not a literal": strings.Replace(clientSource,
			`localBasePath + "/v2/things/{thing_id}"`, "localBasePath + dynamic()", 1),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := indexClient(checkSource(t, source))
			want := "ThingsApiService.GetThingExecute: found no localVarHTTPMethod constant " +
				"and localVarPath literal"
			if err == nil || err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
		})
	}
}

// fakeProvider registers one resource and one data source, and fails to give the
// schema that broken names: "provider", "resource" or "data source".
type fakeProvider struct{ broken string }

func (p fakeProvider) Metadata(_ context.Context, _ tfprovider.MetadataRequest,
	resp *tfprovider.MetadataResponse,
) {
	resp.TypeName = "fake"
}

func (p fakeProvider) Schema(_ context.Context, _ tfprovider.SchemaRequest,
	resp *tfprovider.SchemaResponse,
) {
	resp.Schema.Attributes = map[string]providerschema.Attribute{
		"api_key": providerschema.StringAttribute{Optional: true},
	}
	breakSchema(&resp.Diagnostics, p.broken == "provider")
}

func (p fakeProvider) Configure(context.Context, tfprovider.ConfigureRequest,
	*tfprovider.ConfigureResponse,
) {
}

func (p fakeProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		func() resource.Resource { return fakeResource{broken: p.broken == "resource"} },
	}
}

func (p fakeProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		func() datasource.DataSource { return fakeDataSource{broken: p.broken == "data source"} },
	}
}

func breakSchema(diags *diag.Diagnostics, broken bool) {
	if broken {
		diags.AddError("Bad schema", "the schema is broken")
	}
}

type fakeResource struct{ broken bool }

func (r fakeResource) Metadata(_ context.Context, req resource.MetadataRequest,
	resp *resource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_thing"
}

func (r fakeResource) Schema(_ context.Context, _ resource.SchemaRequest,
	resp *resource.SchemaResponse,
) {
	resp.Schema.Attributes = map[string]resourceschema.Attribute{
		"key": resourceschema.StringAttribute{Required: true},
	}
	resp.Schema.Blocks = map[string]resourceschema.Block{
		"rule": resourceschema.ListNestedBlock{},
	}
	breakSchema(&resp.Diagnostics, r.broken)
}

func (fakeResource) Create(context.Context, resource.CreateRequest, *resource.CreateResponse) {}

func (fakeResource) Read(context.Context, resource.ReadRequest, *resource.ReadResponse) {}

func (fakeResource) Update(context.Context, resource.UpdateRequest, *resource.UpdateResponse) {}

func (fakeResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {}

type fakeDataSource struct{ broken bool }

func (d fakeDataSource) Metadata(_ context.Context, req datasource.MetadataRequest,
	resp *datasource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_thing"
}

func (d fakeDataSource) Schema(_ context.Context, _ datasource.SchemaRequest,
	resp *datasource.SchemaResponse,
) {
	resp.Schema.Attributes = map[string]datasourceschema.Attribute{
		"key": datasourceschema.StringAttribute{Required: true},
	}
	breakSchema(&resp.Diagnostics, d.broken)
}

func (fakeDataSource) Read(context.Context, datasource.ReadRequest, *datasource.ReadResponse) {}

func TestProviderSurfaces(t *testing.T) {
	var f facts
	if err := providerSurfaces(fakeProvider{}, &f); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"provider":        {"api_key"},
		"fake_thing":      {"key", "rule"},
		"data.fake_thing": {"key"},
	}
	if !reflect.DeepEqual(f.attributes, want) {
		t.Errorf("attributes = %q, want %q", f.attributes, want)
	}
	if f.resources != 1 || f.dataSources != 1 {
		t.Errorf("%d resources and %d data sources, want 1 and 1", f.resources, f.dataSources)
	}

	for broken, surface := range map[string]string{
		"provider":    "provider",
		"resource":    "fake_thing",
		"data source": "data.fake_thing",
	} {
		t.Run("the "+broken+" schema fails", func(t *testing.T) {
			err := providerSurfaces(fakeProvider{broken: broken}, &facts{})
			want := "reading the schema of " + surface + ": Bad schema: the schema is broken"
			if err == nil || err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
		})
	}
}
