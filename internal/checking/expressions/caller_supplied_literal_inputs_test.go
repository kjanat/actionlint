package expressions

import "testing"

func TestInputValueIsSourceControlledLiteral(t *testing.T) {
	t.Parallel()
	enclosing := callerSuppliedLiteralInputNames{"flags": {}}
	for _, tc := range []struct {
		value     string
		enclosing callerSuppliedLiteralInputNames
		want      bool
	}{
		{"--check", nil, true},
		{"", nil, true},
		{"--check\n--verbose\n", nil, true},
		{"}} --check", nil, true},
		{"${{ '--check' }}", enclosing, false},
		{"${{ inputs.flags }}", enclosing, true},
		{"${{ INPUTS.Flags }}", enclosing, true},
		{"${{ inputs['flags'] }}", enclosing, true},
		{"${{ inputs.flags }}", nil, false},
		{"${{ inputs.other }}", enclosing, false},
		{"${{ inputs.flags }}\n", enclosing, false},
		{" ${{ inputs.flags }}", enclosing, false},
		{"${{ inputs.flags }}${{ inputs.flags }}", enclosing, false},
		{"${{ inputs.flags.value }}", enclosing, false},
		{"${{ inputs }}", enclosing, false},
		{"${{ github.flags }}", enclosing, false},
		{"${{ inputs[inputs.flags] }}", enclosing, false},
		{"${{ inputs.flags", enclosing, false},
	} {
		if got := inputValueIsSourceControlledLiteral(tc.value, tc.enclosing); got != tc.want {
			t.Errorf("inputValueIsSourceControlledLiteral(%q, %v) = %t, want %t", tc.value, tc.enclosing, got, tc.want)
		}
	}
}
