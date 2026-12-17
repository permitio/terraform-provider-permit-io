package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"iter"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	tfprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	permit "github.com/permitio/permit-golang/v2"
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
	// sdkModule is the permit-golang v2 module, whose root package permit holds the
	// client and its services.
	sdkModule = "github.com/permitio/permit-golang/v2"
	// sdkModelsPath is the SDK's models package, the Go types its replies decode into.
	sdkModelsPath = sdkModule + "/models"
	// sdkRestPath is the SDK's operation registry, which this walk reads from source:
	// it maps each operation ID to its HTTP method, route and response model. It is
	// internal to the SDK, so the walk loads it with go/packages and reads its
	// Op literals rather than importing it.
	sdkRestPath = sdkModule + "/internal/rest"
	// operationMapFile is the SDK's method-to-operations map, under its module, which
	// names the operations each service method sends. The SDK builds it from its own
	// wire tests, so it is the authoritative map from a call to the operations it
	// reaches.
	operationMapFile = "testdata/operation-map.json"
)

// httpSuffix ends the name of a call that sends a request the provider builds
// itself, through apiclient or with net/http, as mockpermit names it.
const httpSuffix = " (HTTP)"

// providerSurface is the surface name of the provider block, whose configuration
// reads the API key's scope.
const providerSurface = "provider"

// scopeCall is the provider's API key scope request. The provider's Configure reads
// the scope itself through apiclient, before any object, so the SDK's services do
// not. mockpermit serves its route, the scopePath, to every test without a route of
// its own, so the walk ties this call to that route here instead of to mockpermit's
// route table, and the offline coverage tests exempt it as well. Renaming the
// function that sends it is a finding: the scope operation loses its call and the
// renamed call finds no route.
const scopeCall = providerSurface + ".resolveAPIKeyScope" + httpSuffix

// callSite is a call in the provider's source that sends requests to the API.
type callSite struct {
	position string
	// pkg is the provider package's directory under internal/provider, "." for
	// internal/provider itself.
	pkg string
	// call names the call as mockpermit's routes do: <field>.Method for a method of
	// the SDK client's service, where field is the client field that holds the
	// service, such as Tenants.Create, and "<pkg>.<function> (HTTP)" for a request
	// the provider builds itself.
	call string
	// sdk is true for a call through the SDK.
	sdk bool
	// routes are the requests the call sends: the routes of the operations the SDK's
	// operation map gives an SDK call, from mockpermit's route table for a request
	// the provider builds.
	routes []route
	// wire are mockpermit's routes for the call, which the offline tests serve.
	wire []route
}

// facts is what apicoverage learns from the provider and the SDK.
type facts struct {
	sites []callSite
	// sdkOperations is the number of operations in the SDK's operation registry.
	sdkOperations int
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

// gatherFacts loads the provider, mockpermit and the SDK's operation registry from
// source in the module at root, reads the SDK's operation map and reflects over its
// client, and walks them.
func gatherFacts(root string) (facts, error) {
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax |
			packages.NeedTypes | packages.NeedTypesInfo,
		Dir: root,
	}
	pkgs, err := packages.Load(cfg, "./internal/provider/...", "./internal/acctest/mockpermit",
		sdkRestPath)
	if err != nil {
		return facts{}, fmt.Errorf("loading the packages: %w", err)
	}
	var loadErrors []string
	byPath := map[string]*packages.Package{}
	var providerPkgs []*packages.Package
	for _, pkg := range pkgs {
		for _, loadErr := range pkg.Errors {
			loadErrors = append(loadErrors, loadErr.Error())
		}
		byPath[pkg.PkgPath] = pkg
		if pkg.PkgPath == providerPath || strings.HasPrefix(pkg.PkgPath, providerPath+"/") {
			providerPkgs = append(providerPkgs, pkg)
		}
	}
	if len(loadErrors) > 0 {
		return facts{}, fmt.Errorf("loading the packages: %s", strings.Join(loadErrors, "; "))
	}
	for _, path := range []string{mockPath, sdkRestPath} {
		if byPath[path] == nil {
			return facts{}, fmt.Errorf("package %s was not loaded", path)
		}
	}

	sdk, err := newSDKIndex(byPath[sdkRestPath])
	if err != nil {
		return facts{}, err
	}
	mockRoutes, scope, err := readMockRoutes(byPath[mockPath])
	if err != nil {
		return facts{}, err
	}
	f := facts{sdkOperations: len(sdk.ops)}
	for _, pkg := range providerPkgs {
		// apiclient's requests are counted where the provider calls it.
		if pkg.PkgPath == apiClientPath {
			continue
		}
		sites, problems := walkPackage(pkg, root, sdk)
		f.sites = append(f.sites, sites...)
		f.problems = append(f.problems, problems...)
	}
	f.problems = append(f.problems, attachMockRoutes(f.sites, mockRoutes, scope)...)
	slices.SortFunc(f.sites, func(a, b callSite) int {
		return strings.Compare(a.position, b.position)
	})
	models, problems := responseModels(f.sites, sdk.routeModels(), providerModels)
	f.models = models
	f.problems = append(f.problems, problems...)

	if err := providerSurfaces(provider.New("apicoverage")(), &f); err != nil {
		return facts{}, err
	}
	return f, nil
}

// sdkOp is one operation of the SDK's operation registry.
type sdkOp struct {
	route route
	// responseModel is the name of the models type the reply decodes into, "[]Name"
	// when the reply is a JSON array of it, or "" when the SDK reads no model.
	responseModel string
}

// sdkIndex is what the walk knows about the SDK: the operations of its registry, the
// operations each service method sends, the client field that holds each service,
// and the Go type of each model.
type sdkIndex struct {
	// ops maps an operation ID to its route and response model.
	ops map[string]sdkOp
	// methodOps maps a service method, written as the operation map does, such as
	// TenantsService.Create, to the IDs of the operations it sends.
	methodOps map[string][]string
	// serviceFields maps a service type name, such as TenantsService, to the client
	// field that holds it, such as Tenants.
	serviceFields map[string]string
	// modelTypes maps a model type name, such as TenantRead, to its reflect.Type.
	modelTypes map[string]reflect.Type
}

// newSDKIndex reads the SDK's operation registry from the source of restPkg, the
// operation map from the file beside its module, and reflects over the client.
func newSDKIndex(restPkg *packages.Package) (*sdkIndex, error) {
	ops, err := indexRegistry(restPkg)
	if err != nil {
		return nil, err
	}
	if len(restPkg.GoFiles) == 0 {
		return nil, fmt.Errorf("the SDK's %s has no source files", sdkRestPath)
	}
	// restPkg is at <module>/internal/rest; the operation map is under <module>.
	moduleDir := filepath.Dir(filepath.Dir(filepath.Dir(restPkg.GoFiles[0])))
	methodOps, err := readOperationMap(filepath.Join(moduleDir, operationMapFile))
	if err != nil {
		return nil, err
	}
	fields, models := reflectClient()
	return &sdkIndex{
		ops: ops, methodOps: methodOps, serviceFields: fields, modelTypes: models,
	}, nil
}

// indexRegistry reads the SDK's operation registry, the Op literals of its
// defaultOps slice, into an operation ID to route and response model map.
func indexRegistry(pkg *packages.Package) (map[string]sdkOp, error) {
	ops := map[string]sdkOp{}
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
					readOpLiterals(expr, str, ops)
				}
			}
		}
	}
	if len(ops) == 0 {
		return nil, fmt.Errorf("read no operations from the SDK's %s; it no longer declares its "+
			"operations as a slice of Op literals", sdkRestPath)
	}
	return ops, nil
}

// readOpLiterals reads every Op literal of a slice literal into ops, keyed by ID.
func readOpLiterals(expr ast.Expr, str func(ast.Expr) string, ops map[string]sdkOp) {
	slice, ok := expr.(*ast.CompositeLit)
	if !ok {
		return
	}
	for _, element := range slice.Elts {
		opLit, ok := element.(*ast.CompositeLit)
		if !ok {
			continue
		}
		var id, method string
		var op sdkOp
		for _, field := range opLit.Elts {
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
				method = str(keyed.Value)
			case "Route":
				op.route.path = str(keyed.Value)
			case "ResponseModel":
				op.responseModel = str(keyed.Value)
			}
		}
		op.route.method = method
		if id != "" && op.route.method != "" && strings.HasPrefix(op.route.path, "/") {
			ops[id] = op
		}
	}
}

// readOperationMap reads the SDK's method-to-operations map from path. It maps each
// service method, written TypeName.Method, to the IDs of the operations it sends.
func readOperationMap(path string) (map[string][]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading the SDK's operation map: %w; the SDK no longer ships %s "+
			"beside its module, or apicoverage looks for it in the wrong place", err,
			operationMapFile)
	}
	var file struct {
		Methods map[string][]string `json:"methods"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parsing the SDK's operation map %s: %w", path, err)
	}
	if len(file.Methods) == 0 {
		return nil, fmt.Errorf("the SDK's operation map %s has no methods", path)
	}
	return file.Methods, nil
}

// reflectClient reflects over the SDK client: it maps each service type name to the
// client field that holds it, and each model type the services return to its
// reflect.Type.
func reflectClient() (map[string]string, map[string]reflect.Type) {
	fields := map[string]string{}
	models := map[string]reflect.Type{}
	client := reflect.TypeFor[permit.Client]()
	for i := range client.NumField() {
		field := client.Field(i)
		if field.Type.Kind() != reflect.Pointer {
			continue
		}
		service := field.Type.Elem()
		if !strings.HasSuffix(service.Name(), "Service") {
			continue
		}
		fields[service.Name()] = field.Name
		pointer := reflect.PointerTo(service)
		for j := range pointer.NumMethod() {
			if model := returnedModel(pointer.Method(j).Func.Type()); model != nil {
				models[model.Name()] = model
			}
		}
	}
	return fields, models
}

// returnedModel returns the SDK model a service method returns, or nil: the first
// result, with a pointer, slice, Page wrapper or iterator stripped, when it is a
// type of the SDK's models package. It reads the item of a Page from its Data
// field, and the item of an iterator from the first argument of its yield function.
func returnedModel(method reflect.Type) reflect.Type {
	if method.NumOut() == 0 {
		return nil
	}
	out := method.Out(0)
	// An iterator, iter.Seq2[T, error], is func(func(T, error) bool).
	if out.Kind() == reflect.Func && out.NumIn() == 1 {
		if yield := out.In(0); yield.Kind() == reflect.Func && yield.NumIn() >= 1 {
			out = yield.In(0)
		}
	}
	for out.Kind() == reflect.Pointer {
		out = out.Elem()
	}
	// A page, permit.Page[T], holds its items in a Data slice.
	if out.Kind() == reflect.Struct && out.PkgPath() == sdkModule {
		if data, ok := out.FieldByName("Data"); ok && data.Type.Kind() == reflect.Slice {
			out = data.Type.Elem()
		}
	}
	for out.Kind() == reflect.Pointer || out.Kind() == reflect.Slice {
		out = out.Elem()
	}
	if out.PkgPath() == sdkModelsPath {
		return out
	}
	return nil
}

// routeModels returns the Go type each SDK operation decodes its response into, by
// the key of the operation's route, for the operations whose response model is a
// type of the models package the client's services return. An array response model,
// written "[]Name", keeps the item type; responseModels and the decode check read
// the response schema to tell an array reply from an object one.
func (s *sdkIndex) routeModels() map[string]reflect.Type {
	models := map[string]reflect.Type{}
	for _, op := range s.ops {
		name := strings.TrimPrefix(op.responseModel, "[]")
		if model := s.modelTypes[name]; name != "" && model != nil {
			models[op.route.key()] = model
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

// sdkServiceCall returns the service call fn makes, or false when fn is not a method
// of the SDK client's service. name is the call as mockpermit names it,
// <field>.Method, and mapKey is the key of the operation map, TypeName.Method.
func (s *sdkIndex) sdkServiceCall(fn *types.Func) (name, mapKey string, ok bool) {
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != sdkModule {
		return "", "", false
	}
	service := methodReceiver(fn)
	field, isService := s.serviceFields[service]
	if !isService {
		return "", "", false
	}
	return field + "." + fn.Name(), service + "." + fn.Name(), true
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
	if fn.Pkg() == nil || fn.Pkg().Path() != apiClientPath {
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

// isHTTPRequest reports whether fn is a net/http function, or a method of
// http.Client, that builds or sends a request.
func isHTTPRequest(fn *types.Func) bool {
	if fn.Pkg() == nil || fn.Pkg().Path() != "net/http" ||
		!slices.Contains(httpRequestFuncs, fn.Name()) {
		return false
	}
	receiver := methodReceiver(fn)
	return receiver == "" || receiver == "Client"
}

// walkPackage returns the call sites in a provider package, and a problem for each
// service method or apiclient request that is used but not called directly, so its
// requests cannot be told, and for each SDK service method the operation map does
// not list, whose requests cannot be told either.
func walkPackage(pkg *packages.Package, root string, sdk *sdkIndex) ([]callSite, []string) {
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
				if callee == nil || callee.Pkg() == nil {
					return true
				}
				site := callSite{position: relativePosition(pkg.Fset, call.Pos(), root), pkg: dir}
				name, mapKey, isService := sdk.sdkServiceCall(callee)
				switch {
				case isService:
					operations, listed := sdk.methodOps[mapKey]
					if !listed {
						problems = append(problems, fmt.Sprintf("%s: the provider calls %s, which "+
							"the SDK's operation map does not list, so the requests it sends cannot "+
							"be told; add it to the SDK's operation map, or stop calling it",
							site.position, name))
						return true
					}
					site.call = name
					site.sdk = true
					for _, operation := range operations {
						op, known := sdk.ops[operation]
						if !known {
							problems = append(problems, fmt.Sprintf("%s: %s sends %s, which the "+
								"SDK's operation registry does not hold", site.position, name,
								operation))
							continue
						}
						site.routes = append(site.routes, op.route)
					}
					if len(site.routes) == 0 {
						return true
					}
				case isHTTPRequest(callee) || isAPIClientRequest(callee):
					site.call = httpCallPackage(dir) + "." + function + httpSuffix
				default:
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
			_, _, isService := sdk.sdkServiceCall(method)
			if isService || isAPIClientRequest(method) {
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
		return providerSurface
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
// itself, which only mockpermit's route table knows. The scope call is served on
// the scope route, which no route set holds. It returns a problem for a call
// mockpermit has no route for, and for an SDK call that mockpermit serves on a
// route the SDK does not send, so this walk and mockpermit's own must find the same
// calls.
func attachMockRoutes(sites []callSite, mockRoutes map[string][]route, scope route) []string {
	var problems []string
	for i := range sites {
		site := &sites[i]
		site.wire = mockRoutes[site.call]
		if len(site.wire) == 0 && (site.call == scopeCall || slices.Contains(site.routes, scope)) {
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
					"SDK sends %s", site.position, site.call, r, joinRoutes(site.routes)))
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
