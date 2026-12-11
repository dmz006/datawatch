package ops

type APIPath struct {
	Operation string
	Method    string
	Path      string
}

func (r *Registry) OpenAPI() []APIPath {
	var paths []APIPath
	for _, def := range r.All() {
		if rest := def.Names.REST; rest.Method != "" && rest.Path != "" {
			paths = append(paths, APIPath{Operation: def.ID, Method: rest.Method, Path: rest.Path})
		}
	}
	return paths
}
