package engine

import "github.com/d0u9/rhumb/render"

func (m Renderer) memberFor(id string) (render.Member, error) {
	spec, err := m.memberSource(id)
	if err != nil {
		return render.Member{}, err
	}
	return m.instanceContext(id, spec, programTemplate, nil)
}
