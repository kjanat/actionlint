package workflowrun

import (
	"errors"
	"strings"

	"actionlint.kjanat.dev/v2/internal/model/contexts/value"
	"actionlint.kjanat.dev/v2/internal/model/workflows/definition"
	"actionlint.kjanat.dev/v2/internal/model/workflows/matrix"
)

func (v variables) matrixValue(raw definition.RawYAMLValue) (any, error) {
	switch x := raw.(type) {
	case *definition.RawYAMLString:
		if !strings.Contains(x.Value, "${{") {
			return x.ScalarValue(), nil
		}
		if strings.HasPrefix(strings.TrimSpace(x.Value), "${{") && strings.HasSuffix(strings.TrimSpace(x.Value), "}}") {
			if result, err := v.expression(strings.TrimSpace(x.Value)); err == nil {
				return result, nil
			}
		}
		return v.text(x.Value)
	case *definition.RawYAMLArray:
		a := make([]any, 0, len(x.Elems))
		for _, item := range x.Elems {
			y, err := v.matrixValue(item)
			if err != nil {
				return nil, err
			}
			a = append(a, y)
		}
		return a, nil
	case *definition.RawYAMLObject:
		obj := map[string]any{}
		for k, item := range x.Props {
			y, err := v.matrixValue(item)
			if err != nil {
				return nil, err
			}
			obj[k] = y
		}
		return obj, nil
	default:
		return nil, errors.New("invalid matrix value")
	}
}

func (v variables) computedMatrix(m *definition.Matrix) (matrix.Resolution, error) {
	var props []value.Prop
	for k, row := range m.Rows {
		var items any
		if row.Expression != nil {
			x, err := v.expression(row.Expression.Value)
			if err != nil {
				return matrix.Resolution{}, err
			}
			items = x
		} else {
			a := []any{}
			for _, x := range row.Values {
				item, err := v.matrixValue(x)
				if err != nil {
					return matrix.Resolution{}, err
				}
				if _, expr := x.(*definition.RawYAMLString); expr {
					if list, ok := item.([]any); ok {
						a = append(a, list...)
						continue
					}
				}
				a = append(a, item)
			}
			items = a
		}
		o := value.Origin{}
		if row.Name != nil && row.Name.Pos != nil {
			o.Span.Start = *row.Name.Pos
		}
		props = append(props, value.Prop{Name: k, Value: value.FromJSON(items, o)})
	}
	for _, field := range []struct {
		name string
		list *definition.MatrixCombinations
	}{{"include", m.Include}, {"exclude", m.Exclude}} {
		list := field.list
		if list == nil {
			continue
		}
		var items any
		if list.Expression != nil {
			x, err := v.expression(list.Expression.Value)
			if err != nil {
				return matrix.Resolution{}, err
			}
			items = x
		} else {
			a := []any{}
			for _, c := range list.Combinations {
				if c.Expression != nil {
					x, err := v.expression(c.Expression.Value)
					if err != nil {
						return matrix.Resolution{}, err
					}
					if list, ok := x.([]any); ok {
						a = append(a, list...)
					} else {
						a = append(a, x)
					}
					continue
				}
				obj := map[string]any{}
				for k, entry := range c.Assigns {
					x, err := v.matrixValue(entry.Value)
					if err != nil {
						return matrix.Resolution{}, err
					}
					obj[k] = x
				}
				a = append(a, obj)
			}
			items = a
		}
		props = append(props, value.Prop{Name: field.name, Value: value.FromJSON(items, value.Origin{})})
	}
	if len(m.Insertions) > 0 {
		return matrix.Resolution{}, errors.New("computed matrix insertions unavailable")
	}
	return matrix.ResolveRuntime(value.Map(value.Origin{}, props...)), nil
}
