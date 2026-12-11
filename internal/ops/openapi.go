package ops

// APIPath is the web API path and method one definition owns, as the API description files must list it.
type APIPath struct {
	Operation string
	Method    string
	Path      string
}

// OpenAPI lists the paths of the definitions that have a web API route, sorted by operation.
func (r *Registry) OpenAPI() []APIPath {
	var paths []APIPath
	for _, def := range r.All() {
		if rest := def.Names.REST; rest.Method != "" && rest.Path != "" {
			paths = append(paths, APIPath{Operation: def.ID, Method: rest.Method, Path: rest.Path})
		}
	}
	return paths
}
