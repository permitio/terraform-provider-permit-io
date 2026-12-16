package main

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"iter"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	tfprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/permitio/permit-golang/pkg/openapi"
	"github.com/permitio/terraform-provider-permit-io/internal/provider"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/api_keys"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/apiclient"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/conditionsets"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/elements_configs"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/email_configurations"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/email_templates"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/group_resource_instance_role_assignments"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/policy_repos"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/proxy_configs"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/relationship_tuples"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/resource_action_groups"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/resources"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/role_derivations"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/roles"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/tenant_attributes"
	"github.com/permitio/terraform-provider-permit-io/internal/provider/user_attributes"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"
)

const (
	modulePath    = "github.com/permitio/terraform-provider-permit-io"
	providerPath  = modulePath + "/internal/provider"
	apiClientPath = providerPath + "/apiclient"
	mockPath      = modulePath + "/internal/acctest/mockpermit"
	sdkModule     = "github.com/permitio/permit-golang"
	sdkAPIPath    = sdkModule + "/pkg/api"
	sdkClientPath = sdkModule + "/pkg/openapi"
	sdkModelsPath = sdkModule + "/pkg/models"
	// sdkPackages are the SDK's packages, whose source the resolver follows.
	sdkPackages = sdkModule + "/pkg/..."
)

// httpSuffix ends the name of a call that sends a request the provider builds
// itself, through apiclient or with net/http, as mockpermit names it.
const httpSuffix = " (HTTP)"

// providerSurface is the surface name of the provider block, whose configuration
// reads the API key's scope.
const providerSurface = "provider"

// callSite is a call in the provider's source that sends requests to the API.
type callSite struct {
	position string
	// pkg is the provider package's directory under internal/provider, "." for
	// internal/provider itself.
	pkg string
	// call names the call as mockpermit's routes do: Group.Method for the SDK's
	// Api, Service.Operation for the SDK's generated client, and
	// "<pkg>.<function> (HTTP)" for a request the provider builds itself.
	call string
	// sdk is true for a call through the SDK.
	sdk bool
	// routes are the requests the call sends: from the SDK's source for an SDK
	// call, from mockpermit's route table for a request the provider builds.
	routes []route
	// wire are mockpermit's routes for the call, which the offline tests serve.
	wire []route
}

// facts is what apicoverage learns from the provider and the SDK.
type facts struct {
	sites []callSite
	// clientOperations is the number of operations indexed from the SDK's
	// generated client.
	clientOperations int
	// models maps a route key to the Go types the provider decodes the route's
	// response into: the SDK's model for each call through the SDK, and for each
	// request the provider builds itself, the type providerModels gives its call.
	models map[string][]reflect.Type
	// surfaces maps a provider package's directory to the Terraform resources and
	// data sources it registers ("data." before a data source), and "." to the
	// provider block.
	surfaces map[string][]string
	// attributes maps each surface to the names of its top-level attributes and
	// blocks.
	attributes  map[string][]string
	resources   int
	dataSources int
	// problems are the findings of the walk itself.
	problems []string
}

// gatherFacts loads the provider, mockpermit and the SDK's packages from source in
// the module at root, and walks them.
func gatherFacts(root string) (facts, error) {
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax |
			packages.NeedTypes | packages.NeedTypesInfo,
		Dir: root,
	}
	pkgs, err := packages.Load(cfg, "./internal/provider/...", "./internal/acctest/mockpermit",
		sdkPackages)
	if err != nil {
		return facts{}, fmt.Errorf("loading the packages: %w", err)
	}
	var loadErrors []string
	byPath := map[string]*packages.Package{}
	var providerPkgs, sdkPkgs []*packages.Package
	for _, pkg := range pkgs {
		for _, loadErr := range pkg.Errors {
			loadErrors = append(loadErrors, loadErr.Error())
		}
		byPath[pkg.PkgPath] = pkg
		switch {
		case pkg.PkgPath == providerPath || strings.HasPrefix(pkg.PkgPath, providerPath+"/"):
			providerPkgs = append(providerPkgs, pkg)
		case strings.HasPrefix(pkg.PkgPath, sdkModule+"/"):
			sdkPkgs = append(sdkPkgs, pkg)
		}
	}
	if len(loadErrors) > 0 {
		return facts{}, fmt.Errorf("loading the packages: %s", strings.Join(loadErrors, "; "))
	}
	for _, path := range []string{mockPath, sdkAPIPath, sdkClientPath} {
		if byPath[path] == nil {
			return facts{}, fmt.Errorf("package %s was not loaded", path)
		}
	}

	clientRoutes, err := indexClient(byPath[sdkClientPath])
	if err != nil {
		return facts{}, err
	}
	mockRoutes, scope, err := readMockRoutes(byPath[mockPath])
	if err != nil {
		return facts{}, err
	}
	f := facts{clientOperations: len(clientRoutes)}
	resolver := newSDKResolver(sdkPkgs)
	if err := resolver.knowsLazyContextLoad(); err != nil {
		return facts{}, err
	}
	for _, pkg := range providerPkgs {
		// apiclient's requests are counted where the provider calls it.
		if pkg.PkgPath == apiClientPath {
			continue
		}
		sites, problems := walkPackage(pkg, root, resolver, clientRoutes)
		f.sites = append(f.sites, sites...)
		f.problems = append(f.problems, problems...)
	}
	f.problems = append(f.problems, attachMockRoutes(f.sites, mockRoutes, scope)...)
	slices.SortFunc(f.sites, func(a, b callSite) int {
		return strings.Compare(a.position, b.position)
	})
	models, problems := responseModels(f.sites, clientModels(clientRoutes), providerModels)
	f.models = models
	f.problems = append(f.problems, problems...)

	if err := providerSurfaces(provider.New("apicoverage")(), &f); err != nil {
		return facts{}, err
	}
	return f, nil
}

// indexClient returns the route of every operation of the SDK's generated client,
// by Service.Operation, read from the operation's Execute method: its
// localVarHTTPMethod and the path literal of its localVarPath.
func indexClient(pkg *packages.Package) (map[string]route, error) {
	routes := map[string]route{}
	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || fn.Body == nil {
				continue
			}
			operation, isExecute := strings.CutSuffix(fn.Name.Name, "Execute")
			service := receiverName(fn)
			if !isExecute || !isClientService(service) {
				continue
			}
			r, err := executeRoute(pkg.TypesInfo, fn)
			if err != nil {
				return nil, fmt.Errorf("%s.%s: %w", service, fn.Name.Name, err)
			}
			routes[service+"."+operation] = r
		}
	}
	return routes, nil
}

// isClientService reports whether a type name is a service of the SDK's generated
// client, such as TenantsApiService or ProxyConfigAPIService.
func isClientService(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), "apiservice")
}

// receiverName returns the name of a method's receiver type, without a pointer.
func receiverName(fn *ast.FuncDecl) string {
	expr := fn.Recv.List[0].Type
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	if ident, ok := expr.(*ast.Ident); ok {
		return ident.Name
	}
	return ""
}

// executeRoute reads the HTTP method and path a generated Execute method sends.
func executeRoute(info *types.Info, fn *ast.FuncDecl) (route, error) {
	var r route
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.ValueSpec:
			for i, name := range n.Names {
				if name.Name == "localVarHTTPMethod" && i < len(n.Values) {
					if value := info.Types[n.Values[i]].Value; value != nil &&
						value.Kind() == constant.String {
						r.method = constant.StringVal(value)
					}
				}
			}
		case *ast.AssignStmt:
			ident, ok := n.Lhs[0].(*ast.Ident)
			if !ok || ident.Name != "localVarPath" || n.Tok != token.DEFINE || len(n.Rhs) != 1 {
				return true
			}
			if sum, ok := n.Rhs[0].(*ast.BinaryExpr); ok {
				if literal, ok := sum.Y.(*ast.BasicLit); ok && literal.Kind == token.STRING {
					r.path, _ = strconv.Unquote(literal.Value)
				}
			}
		}
		return true
	})
	if r.method == "" || !strings.HasPrefix(r.path, "/") {
		return r, errors.New("found no localVarHTTPMethod constant and localVarPath literal")
	}
	return r, nil
}

// clientModels returns the Go type each generated client operation decodes its
// response into, by the key of the operation's route, for types of the SDK's
// models package.
func clientModels(clientRoutes map[string]route) map[string]reflect.Type {
	models := map[string]reflect.Type{}
	client := reflect.TypeFor[openapi.APIClient]()
	for i := range client.NumField() {
		service := client.Field(i).Type
		if service.Kind() != reflect.Pointer {
			continue
		}
		for j := range service.NumMethod() {
			method := service.Method(j)
			operation, ok := strings.CutSuffix(method.Name, "Execute")
			r, known := clientRoutes[service.Elem().Name()+"."+operation]
			if !ok || !known || method.Type.NumOut() < 3 {
				continue
			}
			result := method.Type.Out(0)
			element := result
			for element.Kind() == reflect.Pointer || element.Kind() == reflect.Slice {
				element = element.Elem()
			}
			if element.PkgPath() == sdkModelsPath {
				models[r.key()] = result
			}
		}
	}
	return models
}

// providerModels are the types the provider decodes the answers to the requests it
// builds itself into, by call name, where those are not the SDK's models. A call
// that is not listed decodes its answer into the SDK's model of its route; a nil
// type is a call whose answer the provider does not decode.
var providerModels = map[string]reflect.Type{
	"api_keys.create (HTTP)":             reflect.TypeFor[*api_keys.APIKeyRead](),
	"api_keys.read (HTTP)":               reflect.TypeFor[*api_keys.APIKeyRead](),
	"api_keys.readEnvironment (HTTP)":    reflect.TypeFor[*api_keys.ScopeObject](),
	"api_keys.readEnvironmentKey (HTTP)": reflect.TypeFor[*api_keys.APIKeyRead](),
	"api_keys.readProject (HTTP)":        reflect.TypeFor[*api_keys.ScopeObject](),

	"conditionsets.Create (HTTP)": reflect.TypeFor[*conditionsets.ConditionSetRead](),
	"conditionsets.Update (HTTP)": reflect.TypeFor[*conditionsets.ConditionSetRead](),
	"conditionsets.get (HTTP)":    reflect.TypeFor[*conditionsets.ConditionSetRead](),

	"elements_configs.create (HTTP)": nil,
	"elements_configs.read (HTTP)":   reflect.TypeFor[*elements_configs.ConfigRead](),
	"elements_configs.update (HTTP)": nil,

	"email_templates.read (HTTP)":        reflect.TypeFor[*email_templates.EmailTemplateRead](),
	"email_templates.write (HTTP)":       reflect.TypeFor[*email_templates.EmailTemplateRead](),
	"email_configurations.read (HTTP)":   reflect.TypeFor[*emailConfigurationRead](),
	"email_configurations.upsert (HTTP)": reflect.TypeFor[*emailConfigurationRead](),

	"group_resource_instance_role_assignments.findRole (HTTP)":    reflect.TypeFor[*groupRolePage](),
	"group_resource_instance_role_assignments.groupTenant (HTTP)": reflect.TypeFor[*groupTenantRead](),

	"policy_repos.create (HTTP)":      reflect.TypeFor[*policy_repos.PolicyRepoRead](),
	"policy_repos.read (HTTP)":        reflect.TypeFor[*policy_repos.PolicyRepoRead](),
	"policy_repos.readActive (HTTP)":  reflect.TypeFor[*policy_repos.PolicyRepoRead](),
	"policy_repos.readProject (HTTP)": nil,

	"proxy_configs.create (HTTP)": reflect.TypeFor[*proxy_configs.ProxyConfigRead](),
	"proxy_configs.get (HTTP)":    reflect.TypeFor[*proxy_configs.ProxyConfigRead](),
	"proxy_configs.update (HTTP)": reflect.TypeFor[*proxy_configs.ProxyConfigRead](),

	"relationship_tuples.create (HTTP)": reflect.TypeFor[*relationship_tuples.TupleRead](),
	"relationship_tuples.find (HTTP)":   reflect.TypeFor[*tuplePage](),

	"resource_action_groups.create (HTTP)": reflect.TypeFor[*resource_action_groups.ActionGroupRead](),
	"resource_action_groups.delete (HTTP)": nil,
	"resource_action_groups.read (HTTP)":   reflect.TypeFor[*resource_action_groups.ActionGroupRead](),
	"resource_action_groups.update (HTTP)": reflect.TypeFor[*resource_action_groups.ActionGroupRead](),

	"resources.ResourceCreate (HTTP)": reflect.TypeFor[*resources.ResourceRead](),
	"resources.ResourceRead (HTTP)":   reflect.TypeFor[*resources.ResourceRead](),
	"resources.ResourceUpdate (HTTP)": reflect.TypeFor[*resources.ResourceRead](),

	"role_derivations.putConditions (HTTP)":  reflect.TypeFor[*role_derivations.DerivationSettings](),
	"role_derivations.readConditions (HTTP)": reflect.TypeFor[*role_derivations.DerivedRoleRead](),

	"roles.assignResourceRolePermissions (HTTP)": nil,
	"roles.assignRolePermissions (HTTP)":         nil,
	"roles.createResourceRole (HTTP)":            reflect.TypeFor[*roles.RoleRead](),
	"roles.createRole (HTTP)":                    reflect.TypeFor[*roles.RoleRead](),
	"roles.readResourceRole (HTTP)":              reflect.TypeFor[*roles.RoleRead](),
	"roles.readRole (HTTP)":                      reflect.TypeFor[*roles.RoleRead](),
	"roles.removeResourceRolePermissions (HTTP)": nil,
	"roles.removeRolePermissions (HTTP)":         nil,
	"roles.updateResourceRole (HTTP)":            nil,
	"roles.updateRole (HTTP)":                    nil,

	"user_attributes.Create (HTTP)": reflect.TypeFor[*user_attributes.AttributeRead](),
	"user_attributes.Read (HTTP)":   reflect.TypeFor[*user_attributes.AttributeRead](),
	"user_attributes.Update (HTTP)": reflect.TypeFor[*user_attributes.AttributeRead](),

	"tenant_attributes.Create (HTTP)": reflect.TypeFor[*tenant_attributes.AttributeRead](),
	"tenant_attributes.Read (HTTP)":   reflect.TypeFor[*tenant_attributes.AttributeRead](),
	"tenant_attributes.Update (HTTP)": reflect.TypeFor[*tenant_attributes.AttributeRead](),
}

// emailConfigurationRead is the answer the provider reads an email configuration's
// upsert and read into.
type emailConfigurationRead = email_configurations.EmailConfigurationRead

// tuplePage is a page of the relationship tuple list as the provider reads it.
type tuplePage = apiclient.Page[relationship_tuples.TupleRead]

// groupRolePage is a page of a group's role list as the provider reads it.
type groupRolePage = apiclient.Page[group_resource_instance_role_assignments.GroupRoleRead]

// groupTenantRead is the answer to the provider's direct read of a group.
type groupTenantRead = group_resource_instance_role_assignments.GroupTenantRead

// responseModels returns the types that the calls sending each route decode its
// answer into, by route key, in the order of sites. A call through the SDK decodes
// into the SDK's model of the route. A request the provider builds itself decodes
// into the type registered for its call, and a nil type is a call whose answer the
// provider does not decode, which adds nothing to the route. A call that is not
// registered is taken to decode into the SDK's model of its route. It also returns
// a finding for a registered call that no call site of the provider makes, or that
// goes through the SDK.
func responseModels(sites []callSite, sdkModels map[string]reflect.Type,
	registered map[string]reflect.Type,
) (map[string][]reflect.Type, []string) {
	models := map[string][]reflect.Type{}
	for _, site := range sites {
		for _, r := range site.routes {
			model := sdkModels[r.key()]
			if provided, listed := registered[site.call]; listed && !site.sdk {
				model = provided
			}
			if model != nil && !slices.Contains(models[r.key()], model) {
				models[r.key()] = append(models[r.key()], model)
			}
		}
	}
	var problems []string
	for _, call := range slices.Sorted(maps.Keys(registered)) {
		found := false
		for _, site := range sites {
			if site.call != call {
				continue
			}
			found = true
			if site.sdk {
				problems = append(problems, fmt.Sprintf("%s: providerModels lists %s, which "+
					"goes through the SDK and decodes into the SDK's model", site.position, call))
			}
		}
		if !found {
			problems = append(problems, fmt.Sprintf("providerModels lists %s, which no call "+
				"site of the provider sends; remove it", call))
		}
	}
	return models, problems
}

// lazyContextLoad is the SDK function that sends the API key scope request when a
// client has no context, which the SDK's Api methods call before their own
// requests. The resolver does not follow it: the provider gives its client a
// context, and reads the scope itself for the provider block.
const lazyContextLoad = "(*" + sdkAPIPath + ".permitBaseApi).loadPermitContext"

// sdkResolver finds the requests a function of the SDK sends, following its calls
// through the SDK's source.
type sdkResolver struct {
	funcs map[string]sdkFunc
	memo  map[string]requests
}

// sdkFunc is a function of the SDK, with the type information of its package.
type sdkFunc struct {
	decl *ast.FuncDecl
	info *types.Info
}

// requests are what a function of the SDK sends.
type requests struct {
	// operations are the generated client operations it calls, directly or through
	// other functions of the SDK, as sorted Service.Operation names.
	operations []string
	// http is true when it, or a function of the SDK it calls, builds a net/http
	// request of its own, which is no operation of the generated client.
	http bool
}

func newSDKResolver(pkgs []*packages.Package) *sdkResolver {
	r := &sdkResolver{funcs: map[string]sdkFunc{}, memo: map[string]requests{}}
	for _, pkg := range pkgs {
		for _, file := range pkg.Syntax {
			for _, decl := range file.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
					if obj, ok := pkg.TypesInfo.Defs[fn.Name].(*types.Func); ok {
						r.funcs[obj.FullName()] = sdkFunc{decl: fn, info: pkg.TypesInfo}
					}
				}
			}
		}
	}
	return r
}

// knowsLazyContextLoad returns an error when the SDK's source has no
// lazyContextLoad, since the resolver would then follow the SDK's lazy context
// loading to wherever it moved.
func (r *sdkResolver) knowsLazyContextLoad() error {
	if r.funcs[lazyContextLoad].decl == nil {
		return fmt.Errorf("the SDK has no %s, which loads a client's context lazily and which "+
			"apicoverage does not follow; find the function that does now and update "+
			"lazyContextLoad", lazyContextLoad)
	}
	return nil
}

// resolve returns the requests fn sends.
func (r *sdkResolver) resolve(fn *types.Func) requests {
	name := fn.Origin().FullName()
	if sent, done := r.memo[name]; done {
		return sent
	}
	r.memo[name] = requests{}
	f, ok := r.funcs[name]
	if !ok {
		return requests{}
	}
	found := map[string]bool{}
	var sent requests
	ast.Inspect(f.decl.Body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		callee := typeutil.StaticCallee(f.info, call)
		operation, isClient := clientOperation(callee)
		switch {
		case isClient:
			found[operation] = true
		case callee != nil && callee.Pkg() != nil && isHTTPRequest(callee):
			sent.http = true
		case isSDK(callee) && callee.Origin().FullName() != lazyContextLoad:
			inner := r.resolve(callee)
			for _, operation := range inner.operations {
				found[operation] = true
			}
			sent.http = sent.http || inner.http
		}
		return true
	})
	sent.operations = slices.Sorted(maps.Keys(found))
	r.memo[name] = sent
	return sent
}

// sdkCall is a call of a function of the SDK that sends requests.
type sdkCall struct {
	// name names the call as mockpermit names its routes' operations: Group.Method
	// for a method of the SDK's Api, Service.Operation for an operation of its
	// generated client, and package.Function or package.Type.Method for any other
	// function of the SDK, such as permit.Client.SyncUser.
	name       string
	operations []string
	// problem says why the requests the call sends cannot be told, if they cannot.
	problem string
}

// call returns what a call of fn sends, or false when fn is not a function of the
// SDK or sends nothing. The Execute method of a generated client's request sends
// what the operation that built the request sends, so the walk counts that
// operation's call instead.
func (r *sdkResolver) call(fn *types.Func) (sdkCall, bool) {
	if !isSDK(fn) || isRequestExecute(fn) {
		return sdkCall{}, false
	}
	if operation, isClient := clientOperation(fn); isClient {
		return sdkCall{name: operation, operations: []string{operation}}, true
	}
	call := sdkCall{name: sdkCallName(fn)}
	if isInterfaceMethod(fn) {
		call.problem = call.name + " is called through an interface, so the requests it " +
			"sends cannot be told"
		return call, true
	}
	sent := r.resolve(fn)
	call.operations = sent.operations
	switch {
	case sent.http:
		call.problem = call.name + " sends requests of its own with net/http, which are no " +
			"operations of the SDK's generated client, so they cannot be told"
	case len(sent.operations) > 0:
	case isAPIMethod(fn):
		call.problem = "found no request that " + call.name + " sends in the SDK's source"
	case r.funcs[fn.Origin().FullName()].decl == nil:
		call.problem = "apicoverage did not load the source of " + call.name +
			", so the requests it sends cannot be told"
	default:
		return sdkCall{}, false
	}
	return call, true
}

// isSDK reports whether fn is a function or method of the SDK.
func isSDK(fn *types.Func) bool {
	if fn == nil || fn.Pkg() == nil {
		return false
	}
	path := fn.Pkg().Path()
	return path == sdkModule || strings.HasPrefix(path, sdkModule+"/")
}

// isRequestExecute reports whether fn is the Execute method of a request of the
// SDK's generated client, such as ApiGetTenantRequest.Execute.
func isRequestExecute(fn *types.Func) bool {
	receiver := methodReceiver(fn)
	return fn.Pkg().Path() == sdkClientPath && fn.Name() == "Execute" &&
		strings.HasPrefix(receiver, "Api") && strings.HasSuffix(receiver, "Request")
}

// isInterfaceMethod reports whether fn is a method of an interface.
func isInterfaceMethod(fn *types.Func) bool {
	recv := fn.Signature().Recv()
	return recv != nil && types.IsInterface(recv.Type())
}

// interfaceMethod returns the interface method a call calls, or nil when the call
// is not of an interface method.
func interfaceMethod(info *types.Info, call *ast.CallExpr) *types.Func {
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	method, ok := info.Uses[selector.Sel].(*types.Func)
	if !ok || !isInterfaceMethod(method) {
		return nil
	}
	return method
}

// sdkCallName names a call of a function of the SDK other than an operation of
// its generated client, as sdkCall.name says.
func sdkCallName(fn *types.Func) string {
	receiver := methodReceiver(fn)
	switch {
	case isAPIMethod(fn):
		return receiver + "." + fn.Name()
	case receiver != "":
		return fn.Pkg().Name() + "." + receiver + "." + fn.Name()
	default:
		return fn.Pkg().Name() + "." + fn.Name()
	}
}

// clientOperation returns Service.Operation when fn is an operation, or its
// Execute method, of the SDK's generated client.
func clientOperation(fn *types.Func) (string, bool) {
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != sdkClientPath {
		return "", false
	}
	service := methodReceiver(fn)
	if !isClientService(service) {
		return "", false
	}
	return service + "." + strings.TrimSuffix(fn.Name(), "Execute"), true
}

// methodReceiver returns the name of fn's receiver type, or "" for a function.
func methodReceiver(fn *types.Func) string {
	recv := fn.Signature().Recv()
	if recv == nil {
		return ""
	}
	t := recv.Type()
	if pointer, ok := t.(*types.Pointer); ok {
		t = pointer.Elem()
	}
	if named, ok := t.(*types.Named); ok {
		return named.Obj().Name()
	}
	return ""
}

// httpRequestFuncs are the net/http functions, and methods of http.Client, that
// build or send a request.
var httpRequestFuncs = []string{"NewRequest", "NewRequestWithContext", "Get", "Head", "Post",
	"PostForm"}

// isAPIClientRequest reports whether fn is a function of apiclient that sends a
// request: Client.Do, and WalkPages, which sends its requests through Client.Do.
func isAPIClientRequest(fn *types.Func) bool {
	if fn.Pkg().Path() != apiClientPath {
		return false
	}
	switch receiver := methodReceiver(fn); receiver {
	case "Client":
		return fn.Name() == "Do"
	case "":
		return fn.Origin().Name() == "WalkPages"
	default:
		return false
	}
}

// isAPIMethod reports whether fn is a method of the SDK's Api, such as
// Tenants.Create.
func isAPIMethod(fn *types.Func) bool {
	return fn.Pkg().Path() == sdkAPIPath && methodReceiver(fn) != ""
}

// isHTTPRequest reports whether fn is a net/http function, or a method of
// http.Client, that builds or sends a request.
func isHTTPRequest(fn *types.Func) bool {
	if fn.Pkg().Path() != "net/http" || !slices.Contains(httpRequestFuncs, fn.Name()) {
		return false
	}
	receiver := methodReceiver(fn)
	return receiver == "" || receiver == "Client"
}

// walkPackage returns the call sites in a provider package, and a problem for
// each use of an SDK function that sends requests that is not a direct call, and
// for each SDK call whose requests the resolver cannot tell.
func walkPackage(pkg *packages.Package, root string, resolver *sdkResolver,
	clientRoutes map[string]route,
) ([]callSite, []string) {
	dir := strings.TrimPrefix(strings.TrimPrefix(pkg.PkgPath, providerPath), "/")
	if dir == "" {
		dir = "."
	}
	var sites []callSite
	var problems []string
	for _, file := range pkg.Syntax {
		called := map[*ast.SelectorExpr]bool{}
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
				if selector, ok := call.Fun.(*ast.SelectorExpr); ok {
					called[selector] = true
				}
				callee := typeutil.StaticCallee(pkg.TypesInfo, call)
				if callee == nil {
					callee = interfaceMethod(pkg.TypesInfo, call)
				}
				if callee == nil || callee.Pkg() == nil {
					return true
				}
				site := callSite{position: relativePosition(pkg.Fset, call.Pos(), root), pkg: dir}
				var operations []string
				sdk, sends := resolver.call(callee)
				switch {
				case sends && sdk.problem != "":
					problems = append(problems, site.position+": "+sdk.problem)
					return true
				case sends:
					site.call = sdk.name
					site.sdk = true
					operations = sdk.operations
				case isHTTPRequest(callee) || isAPIClientRequest(callee):
					site.call = httpCallPackage(dir) + "." + function + httpSuffix
				default:
					return true
				}
				for _, operation := range operations {
					r, known := clientRoutes[operation]
					if !known {
						problems = append(problems, fmt.Sprintf("%s: %s calls %s, which has no "+
							"route in the SDK's generated client", site.position, site.call,
							operation))
						continue
					}
					site.routes = append(site.routes, r)
				}
				if site.sdk && len(site.routes) == 0 {
					problems = append(problems, fmt.Sprintf("%s: found no request that %s sends "+
						"in the SDK's source", site.position, site.call))
					return true
				}
				sites = append(sites, site)
				return true
			})
		}
		ast.Inspect(file, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok || called[selector] {
				return true
			}
			method, ok := pkg.TypesInfo.Uses[selector.Sel].(*types.Func)
			if !ok || method.Pkg() == nil {
				return true
			}
			if _, sends := resolver.call(method); sends || isAPIClientRequest(method) {
				position := relativePosition(pkg.Fset, selector.Pos(), root)
				problems = append(problems, fmt.Sprintf("%s: %s is used but not called directly, "+
					"so its requests cannot be told", position, selector.Sel.Name))
			}
			return true
		})
	}
	return sites, problems
}

// httpCallPackage returns the package name that starts the name of a request built
// in the provider package in dir, as mockpermit names it: the directory, or
// provider for internal/provider itself.
func httpCallPackage(dir string) string {
	if dir == "." {
		return "provider"
	}
	return dir
}

// relativePosition returns file:line:column with the file relative to root.
func relativePosition(fset *token.FileSet, pos token.Pos, root string) string {
	position := fset.Position(pos)
	absRoot, err := filepath.Abs(root)
	if err == nil {
		if rel, err := filepath.Rel(absRoot, position.Filename); err == nil {
			position.Filename = filepath.ToSlash(rel)
		}
	}
	return position.String()
}

// readMockRoutes reads mockpermit's route table, by operation, from the constant
// patterns and operations of the Routes literals the package declares, and the
// API key scope route it serves besides them. The route table is checked against
// the SDK and the provider by mockpermit's own tests.
func readMockRoutes(pkg *packages.Package) (map[string][]route, route, error) {
	routesType, ok := pkg.Types.Scope().Lookup("Routes").(*types.TypeName)
	if !ok {
		return nil, route{}, errors.New("mockpermit declares no Routes type")
	}
	scopePath, ok := pkg.Types.Scope().Lookup("scopePath").(*types.Const)
	if !ok || scopePath.Val().Kind() != constant.String {
		return nil, route{}, errors.New("mockpermit declares no scopePath string constant")
	}
	scope := route{method: "GET", path: constant.StringVal(scopePath.Val())}
	routes := map[string][]route{}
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
				for i, name := range value.Names {
					obj := pkg.TypesInfo.Defs[name]
					if obj == nil || !types.Identical(obj.Type(), routesType.Type()) ||
						i >= len(value.Values) {
						continue
					}
					literal, ok := value.Values[i].(*ast.CompositeLit)
					if !ok {
						return nil, route{}, fmt.Errorf("mockpermit.%s is not a Routes literal",
							name.Name)
					}
					if err := readRouteLiteral(pkg.TypesInfo, literal, routes); err != nil {
						return nil, route{}, fmt.Errorf("mockpermit.%s: %w", name.Name, err)
					}
				}
			}
		}
	}
	if len(routes) == 0 {
		return nil, route{}, errors.New("read no routes from mockpermit")
	}
	return routes, scope, nil
}

func readRouteLiteral(info *types.Info, literal *ast.CompositeLit,
	routes map[string][]route,
) error {
	for _, element := range literal.Elts {
		fields, ok := element.(*ast.CompositeLit)
		if !ok || len(fields.Elts) < 2 {
			return errors.New("a route is not a {pattern, operation, handler} literal")
		}
		values := map[string]ast.Expr{"pattern": fields.Elts[0], "operation": fields.Elts[1]}
		for _, field := range fields.Elts {
			if keyed, ok := field.(*ast.KeyValueExpr); ok {
				if key, ok := keyed.Key.(*ast.Ident); ok {
					values[key.Name] = keyed.Value
				}
			}
		}
		pattern, err := constantString(info, values["pattern"])
		if err != nil {
			return err
		}
		operation, err := constantString(info, values["operation"])
		if err != nil {
			return err
		}
		r, err := parseRoute(pattern)
		if err != nil {
			return err
		}
		routes[operation] = append(routes[operation], r)
	}
	return nil
}

func constantString(info *types.Info, expr ast.Expr) (string, error) {
	value := info.Types[expr].Value
	if value == nil || value.Kind() != constant.String {
		return "", fmt.Errorf("%s is not a string constant", types.ExprString(expr))
	}
	return constant.StringVal(value), nil
}

// attachMockRoutes sets each site's wire routes from mockpermit, which serves the
// API key scope to every test, and the routes of a request the provider builds
// itself, which only mockpermit's route table knows. It returns a problem for a
// call mockpermit has no route for, and for an SDK call that mockpermit serves on
// a route the SDK's source does not send, so this walk and mockpermit's own must
// find the same calls.
func attachMockRoutes(sites []callSite, mockRoutes map[string][]route, scope route) []string {
	var problems []string
	for i := range sites {
		site := &sites[i]
		site.wire = mockRoutes[site.call]
		if len(site.wire) == 0 && slices.Contains(site.routes, scope) {
			site.wire = []route{scope}
		}
		if !site.sdk {
			site.routes = site.wire
			if len(site.routes) == 0 {
				problems = append(problems, fmt.Sprintf("%s: mockpermit has no route for %s, "+
					"so the request it sends is unknown", site.position, site.call))
			}
			continue
		}
		if len(site.wire) == 0 {
			problems = append(problems, fmt.Sprintf("%s: mockpermit has no route for %s, so the "+
				"offline tests cannot serve it; add one to its route table", site.position,
				site.call))
			continue
		}
		sent := map[string]bool{}
		for _, r := range site.routes {
			sent[r.key()] = true
		}
		for _, r := range site.wire {
			if !sent[r.key()] {
				problems = append(problems, fmt.Sprintf("%s: mockpermit serves %s on %s, but the "+
					"SDK's source sends %s", site.position, site.call, r, joinRoutes(site.routes)))
			}
		}
	}
	return problems
}

func joinRoutes(routes []route) string {
	names := make([]string, len(routes))
	for i, r := range routes {
		names[i] = r.String()
	}
	return strings.Join(names, ", ")
}

// providerSurfaces sets f's surfaces: the Terraform resources and data sources
// that p registers, by the directory of the package that implements each, how many
// of each there are, and the top-level attributes and blocks of each and of the
// provider block, which is the surface of internal/provider.
func providerSurfaces(p tfprovider.Provider, f *facts) error {
	ctx := context.Background()
	var meta tfprovider.MetadataResponse
	p.Metadata(ctx, tfprovider.MetadataRequest{}, &meta)
	f.surfaces = map[string][]string{".": {providerSurface}}
	f.attributes = map[string][]string{}
	var providerSchema tfprovider.SchemaResponse
	p.Schema(ctx, tfprovider.SchemaRequest{}, &providerSchema)
	if err := f.addAttributes(providerSurface, providerSchema.Diagnostics,
		maps.Keys(providerSchema.Schema.GetAttributes()),
		maps.Keys(providerSchema.Schema.GetBlocks())); err != nil {
		return err
	}
	resources := p.Resources(ctx)
	for _, newResource := range resources {
		r := newResource()
		var metadata resource.MetadataResponse
		r.Metadata(ctx, resource.MetadataRequest{ProviderTypeName: meta.TypeName}, &metadata)
		dir := packageDir(r)
		f.surfaces[dir] = append(f.surfaces[dir], metadata.TypeName)
		var schema resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &schema)
		if err := f.addAttributes(metadata.TypeName, schema.Diagnostics,
			maps.Keys(schema.Schema.GetAttributes()), maps.Keys(schema.Schema.GetBlocks()),
		); err != nil {
			return err
		}
	}
	dataSources := p.DataSources(ctx)
	for _, newDataSource := range dataSources {
		d := newDataSource()
		var metadata datasource.MetadataResponse
		d.Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: meta.TypeName}, &metadata)
		dir := packageDir(d)
		surface := "data." + metadata.TypeName
		f.surfaces[dir] = append(f.surfaces[dir], surface)
		var schema datasource.SchemaResponse
		d.Schema(ctx, datasource.SchemaRequest{}, &schema)
		if err := f.addAttributes(surface, schema.Diagnostics,
			maps.Keys(schema.Schema.GetAttributes()), maps.Keys(schema.Schema.GetBlocks()),
		); err != nil {
			return err
		}
	}
	f.resources, f.dataSources = len(resources), len(dataSources)
	return nil
}

// addAttributes records the names of a surface's top-level attributes and blocks,
// read from its schema, or returns the errors of reading the schema.
func (f *facts) addAttributes(surface string, diags diag.Diagnostics,
	attributes, blocks iter.Seq[string],
) error {
	if diags.HasError() {
		var texts []string
		for _, d := range diags.Errors() {
			texts = append(texts, d.Summary()+": "+d.Detail())
		}
		return fmt.Errorf("reading the schema of %s: %s", surface, strings.Join(texts, "; "))
	}
	names := slices.AppendSeq(slices.Collect(attributes), blocks)
	slices.Sort(names)
	f.attributes[surface] = names
	return nil
}

// packageDir returns the directory under internal/provider of the package that
// declares v's type.
func packageDir(v any) string {
	t := reflect.TypeOf(v)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return strings.TrimPrefix(strings.TrimPrefix(t.PkgPath(), providerPath), "/")
}
