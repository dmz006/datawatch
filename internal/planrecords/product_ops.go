package planrecords

import (
	"encoding/json"
	"net/http"
	"reflect"

	"github.com/dmz006/datawatch/internal/ops"
)

// ProductCreateInput is what product.create takes. A body may carry an actor label too; it is ignored.
type ProductCreateInput struct {
	Title       string     `json:"title" required:"true" desc:"The product's name; unique among products"`
	Goal        string     `json:"goal,omitempty" desc:"What the product is for"`
	Projects    []string   `json:"projects,omitempty" desc:"Registered project names that belong to the product; a project belongs to at most one product"`
	Relations   []Relation `json:"relations,omitempty" desc:"Data-only links between two of the product's projects: from_project, to_project, kind (parity, integration or depends_on), note"`
	RoadmapPlan string     `json:"roadmap_plan,omitempty" desc:"The release plan that is the product's roadmap (id, uid or title)"`
}

// ProductGetInput is what product.get takes.
type ProductGetInput struct {
	Ref string `json:"ref" required:"true" desc:"The product's id, uid or title"`
}

// ProductListInput is what product.list takes.
type ProductListInput struct {
	IncludeArchived bool `json:"include_archived,omitempty" desc:"Also list archived products"`
	ArchivedOnly    bool `json:"archived_only,omitempty" desc:"List archived products only"`
}

// ProductUpdateInput is what product.update takes; a field the call leaves out keeps its value, and an empty list clears one.
type ProductUpdateInput struct {
	Ref         string      `json:"ref" required:"true" desc:"The product's id, uid or title"`
	Title       *string     `json:"title,omitempty" desc:"New name"`
	Goal        *string     `json:"goal,omitempty" desc:"New goal; empty clears it"`
	Projects    *[]string   `json:"projects,omitempty" desc:"The whole new list of registered project names"`
	Relations   *[]Relation `json:"relations,omitempty" desc:"The whole new list of relations; both projects of each must be in the product"`
	RoadmapPlan *string     `json:"roadmap_plan,omitempty" desc:"The release plan that is the roadmap; empty clears it"`
}

// ProductArchiveInput is what product.archive takes.
type ProductArchiveInput struct {
	Ref    string `json:"ref" required:"true" desc:"The product's id, uid or title"`
	Reason string `json:"reason,omitempty" desc:"Why it is archived"`
}

// ProductView is a product as every surface answers it. It has no status: a product's status is derived, never stored.
type ProductView struct {
	ID            string     `json:"id"`
	UID           string     `json:"uid"`
	Title         string     `json:"title"`
	Goal          string     `json:"goal,omitempty"`
	Projects      []string   `json:"projects"`
	Relations     []Relation `json:"relations"`
	RoadmapPlan   string     `json:"roadmap_plan,omitempty"`
	Archived      bool       `json:"archived,omitempty"`
	ArchivedAt    string     `json:"archived_at,omitempty"`
	ArchiveReason string     `json:"archive_reason,omitempty"`
	CreatedAt     string     `json:"created_at"`
	UpdatedAt     string     `json:"updated_at"`
}

// ProductListOutput is what product.list answers.
type ProductListOutput struct {
	Products []ProductView `json:"products"`
}

// NewProductView shows a stored product record; lists are never null.
func NewProductView(r Record) ProductView {
	v := ProductView{
		ID: r.ID, UID: r.UID, Title: r.Title, Goal: r.Goal, Projects: r.Projects, Relations: r.Relations,
		RoadmapPlan: r.RoadmapPlan, Archived: r.Archived, ArchivedAt: r.ArchivedAt, ArchiveReason: r.ArchiveReason,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if v.Projects == nil {
		v.Projects = []string{}
	}
	if v.Relations == nil {
		v.Relations = []Relation{}
	}
	return v
}

const (
	productNotProduced = "today's scope, actor and chat reading rules are not yet carried by the produced adapters"
	productNoScreen    = "no screen yet (operator decision O-7)"
	productNoAPIFile   = "the API description is still written by hand in two files"
	productAutoWrite   = "autonomous:write"
	productAutoRead    = "autonomous:read"
)

type productSpec struct {
	id, summary, description, tool, permission string
	method, path                               string
	input, output                              reflect.Type
	example                                    ops.Example
}

// ProductOperations lists the product operations for the daemon and the tool server to read. The daemon binds their handlers, because it owns the store.
func ProductOperations() []ops.Definition {
	specs := []productSpec{
		{
			id: "product.create", summary: "Create a product", tool: "product_create", permission: productAutoWrite,
			description: "Create a product: a named group of registered projects with an optional goal, data-only relations between its projects and a release plan as its roadmap. A project belongs to at most one product. A product has no stored status.",
			method:      http.MethodPost, path: "/api/products", input: reflect.TypeOf(ProductCreateInput{}), output: reflect.TypeOf(ProductView{}),
			example: ops.Example{Name: "two projects", Input: json.RawMessage(`{"title":"datawatch","projects":["datawatch","datawatch-app"]}`)},
		},
		{
			id: "product.get", summary: "Show one product", tool: "product_get", permission: productAutoRead,
			description: "Show one product by id, uid or title: its goal, projects, relations, roadmap plan and whether it is archived.",
			method:      http.MethodGet, path: "/api/products/get", input: reflect.TypeOf(ProductGetInput{}), output: reflect.TypeOf(ProductView{}),
			example: ops.Example{Name: "by id", Input: json.RawMessage(`{"ref":"datawatch"}`)},
		},
		{
			id: "product.list", summary: "List products", tool: "product_list", permission: productAutoRead,
			description: "List products by title. Archived products are left out unless include_archived or archived_only is set.",
			method:      http.MethodGet, path: "/api/products", input: reflect.TypeOf(ProductListInput{}), output: reflect.TypeOf(ProductListOutput{}),
			example: ops.Example{Name: "with archived", Input: json.RawMessage(`{"include_archived":true}`)},
		},
		{
			id: "product.update", summary: "Change a product", tool: "product_update", permission: productAutoWrite,
			description: "Change a product's title, goal, projects, relations or roadmap plan. A field the call leaves out keeps its value; a list is replaced whole. Removing a project that a relation names is refused unless the same call removes the relation.",
			method:      http.MethodPost, path: "/api/products/update", input: reflect.TypeOf(ProductUpdateInput{}), output: reflect.TypeOf(ProductView{}),
			example: ops.Example{Name: "new goal", Input: json.RawMessage(`{"ref":"datawatch","goal":"Four repositories"}`)},
		},
		{
			id: "product.archive", summary: "Archive a product", tool: "product_archive", permission: productAutoWrite,
			description: "Take a product out of the default lists. It keeps its projects and can still be edited.",
			method:      http.MethodPost, path: "/api/products/archive", input: reflect.TypeOf(ProductArchiveInput{}), output: reflect.TypeOf(ProductView{}),
			example: ops.Example{Name: "with a reason", Input: json.RawMessage(`{"ref":"datawatch","reason":"merged into another"}`)},
		},
	}
	defs := make([]ops.Definition, 0, len(specs))
	for _, s := range specs {
		offered := ops.Offer{Offered: true}
		defs = append(defs, ops.Definition{
			ID: s.id, Summary: s.summary, Description: s.description,
			Examples:   []ops.Example{s.example},
			Tags:       ops.Tags{Area: "plans", Role: "operator"},
			HowTo:      "docs/howto/plan-records.md",
			Input:      s.input,
			Output:     s.output,
			Names:      ops.Names{REST: ops.RESTName{Method: s.method, Path: s.path}, MCP: s.tool},
			Permission: s.permission,
			Level:      "all",
			Mode:       ops.Immediate,
			Surfaces: ops.Surfaces{
				REST: offered, MCP: offered,
				CLI:     ops.Offer{Reason: productNotProduced},
				Chat:    ops.Offer{Reason: productNotProduced},
				OpenAPI: ops.Offer{Reason: productNoAPIFile},
				WebApp:  ops.WebApp{Reason: productNoScreen},
			},
		})
	}
	return defs
}
