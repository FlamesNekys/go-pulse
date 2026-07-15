package main

import (
	"fmt"

	"github.com/getkin/kin-openapi/openapi3"
)

// SplitByAudience строит две копии спеки: public и private.
func SplitByAudience(specPath string) (public, private *openapi3.T, err error) {
	loader := openapi3.NewLoader()
	base, err := loader.LoadFromFile(specPath)
	if err != nil {
		return nil, nil, fmt.Errorf("load: %w", err)
	}
	public = filterAudience(base, AudiencePublic)
	private = filterAudience(base, AudiencePrivate)
	return public, private, nil
}

// filterAudience оставляет в копии спеки только операции нужной аудитории.
func filterAudience(src *openapi3.T, want Audience) *openapi3.T {
	out := *src // поверхностная копия документа
	paths := openapi3.NewPaths()
	for p, item := range src.Paths.Map() {
		kept := &openapi3.PathItem{}
		found := false
		for method, op := range item.Operations() {
			if audienceOf(op) == want {
				kept.SetOperation(method, op)
				found = true
			}
		}
		if found {
			paths.Set(p, kept)
		}
	}
	out.Paths = paths
	return &out
}
