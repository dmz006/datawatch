package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/dmz006/datawatch/internal/ops"
	"github.com/dmz006/datawatch/internal/planrecords"
)

// productOpError gives a refusal from the product store the status a route would answer.
type productOpError struct {
	text   string
	status int
}

func (e productOpError) Error() string   { return e.text }
func (e productOpError) HTTPStatus() int { return e.status }

var errProductsUnavailable = productOpError{"plan records are not available", http.StatusServiceUnavailable}

// productOpFailure words a store refusal for a product, since the store's own text names plans.
func productOpFailure(err error, ref string) error {
	var title *planrecords.ErrTitleConflict
	var held *planrecords.ErrLinkConflict
	var bad *planrecords.ErrInvalid
	switch {
	case errors.Is(err, planrecords.ErrNotFound):
		return productOpError{fmt.Sprintf("no product matches %q", ref), http.StatusNotFound}
	case errors.As(err, &title):
		return productOpError{fmt.Sprintf("a product titled %q already exists (%s)", title.Title, title.Existing.ID), http.StatusConflict}
	case errors.As(err, &held):
		return productOpError{fmt.Sprintf("project %q already belongs to product %q; remove it there first", held.ID, held.Holder), http.StatusConflict}
	case errors.As(err, &bad):
		return productOpError{bad.Reason, http.StatusBadRequest}
	}
	return err
}

// mountProductOperations serves each product path through the registry; a method with no definition, or a daemon not yet started, is refused.
func (s *Server) mountProductOperations(mux *http.ServeMux, reg *ops.Registry) {
	seen := map[string]bool{}
	for _, def := range planrecords.ProductOperations() {
		path := def.Names.REST.Path
		if seen[path] {
			continue
		}
		seen[path] = true
		mux.HandleFunc(path, s.opsRoute(reg, path, func(w http.ResponseWriter, r *http.Request) {
			for _, d := range planrecords.ProductOperations() {
				if d.Names.REST == (ops.RESTName{Method: r.Method, Path: path}) {
					http.Error(w, "product operations are not available", http.StatusServiceUnavailable)
					return
				}
			}
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}))
	}
}

// bindProductOperations puts the product definitions in the registry with their handlers.
// The daemon wires the plan store before the pause state; with no plan store the routes answer unavailable.
func (s *HTTPServer) bindProductOperations() {
	if s.api == nil || s.api.planRecords == nil {
		return
	}
	handlers := map[string]ops.Handler{
		"product.create":  s.api.productCreateHandler,
		"product.get":     s.api.productGetHandler,
		"product.list":    s.api.productListHandler,
		"product.update":  s.api.productUpdateHandler,
		"product.archive": s.api.productArchiveHandler,
	}
	for _, def := range planrecords.ProductOperations() {
		if _, done := s.operations.Get(def.ID); done {
			continue
		}
		// A bad definition is a mistake in the source that every start would hit.
		if err := s.operations.Register(def); err != nil {
			panic(err)
		}
		if err := s.operations.Bind(def.ID, handlers[def.ID]); err != nil {
			panic(err)
		}
	}
}

// checkProductProjects refuses a project name the daemon has not registered; the store knows only the form of a name.
func (s *Server) checkProductProjects(names []string, already []string) error {
	for _, name := range names {
		if s.cfg != nil {
			if _, ok := s.cfg.Projects[name]; ok {
				continue
			}
		}
		// A project that left the registry later stays in its product until the product is edited.
		held := false
		for _, a := range already {
			held = held || a == name
		}
		if !held {
			return productOpError{fmt.Sprintf("project %q is not a registered project", name), http.StatusBadRequest}
		}
	}
	return nil
}

func (s *Server) productCreateHandler(_ context.Context, call ops.Call, in any) (any, error) {
	given := in.(planrecords.ProductCreateInput)
	if s.planRecords == nil {
		return nil, errProductsUnavailable
	}
	if err := s.checkProductProjects(given.Projects, nil); err != nil {
		return nil, err
	}
	rec, err := s.planRecords.CreateProduct(planrecords.ProductPatch{
		Title: &given.Title, Goal: &given.Goal, Projects: &given.Projects, Relations: &given.Relations,
		RoadmapPlan: &given.RoadmapPlan, Actor: call.Caller.Observed(),
	})
	if err != nil {
		return nil, productOpFailure(err, given.Title)
	}
	return planrecords.NewProductView(rec), nil
}

func (s *Server) productGetHandler(_ context.Context, _ ops.Call, in any) (any, error) {
	given := in.(planrecords.ProductGetInput)
	if s.planRecords == nil {
		return nil, errProductsUnavailable
	}
	rec, err := s.planRecords.GetProduct(given.Ref)
	if err != nil {
		return nil, productOpFailure(err, given.Ref)
	}
	return planrecords.NewProductView(rec), nil
}

func (s *Server) productListHandler(_ context.Context, _ ops.Call, in any) (any, error) {
	given := in.(planrecords.ProductListInput)
	if s.planRecords == nil {
		return nil, errProductsUnavailable
	}
	out := planrecords.ProductListOutput{Products: []planrecords.ProductView{}}
	for _, rec := range s.planRecords.ListProducts(planrecords.ArchiveScope{IncludeArchived: given.IncludeArchived, ArchivedOnly: given.ArchivedOnly}) {
		out.Products = append(out.Products, planrecords.NewProductView(rec))
	}
	return out, nil
}

func (s *Server) productUpdateHandler(_ context.Context, call ops.Call, in any) (any, error) {
	given := in.(planrecords.ProductUpdateInput)
	if s.planRecords == nil {
		return nil, errProductsUnavailable
	}
	current, err := s.planRecords.GetProduct(given.Ref)
	if err != nil {
		return nil, productOpFailure(err, given.Ref)
	}
	if given.Projects != nil {
		if err := s.checkProductProjects(*given.Projects, current.Projects); err != nil {
			return nil, err
		}
	}
	rec, err := s.planRecords.UpdateProduct(current.UID, planrecords.ProductPatch{
		Title: given.Title, Goal: given.Goal, Projects: given.Projects, Relations: given.Relations,
		RoadmapPlan: given.RoadmapPlan, Actor: call.Caller.Observed(),
	})
	if err != nil {
		return nil, productOpFailure(err, given.Ref)
	}
	return planrecords.NewProductView(rec), nil
}

func (s *Server) productArchiveHandler(_ context.Context, call ops.Call, in any) (any, error) {
	given := in.(planrecords.ProductArchiveInput)
	if s.planRecords == nil {
		return nil, errProductsUnavailable
	}
	rec, err := s.planRecords.ArchiveProduct(given.Ref, given.Reason, call.Caller.Observed())
	if err != nil {
		return nil, productOpFailure(err, given.Ref)
	}
	return planrecords.NewProductView(rec), nil
}
