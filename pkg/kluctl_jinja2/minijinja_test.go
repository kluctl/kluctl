package kluctl_jinja2

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kluctl/kluctl/lib/go-jinja2"
	"github.com/stretchr/testify/require"
)

func miniRenderer(t *testing.T, strict bool) *jinja2.Jinja2 {
	t.Helper()
	r, err := NewRenderer(t.Context(), RendererOptions{Strict: strict, ExperimentalMiniJinja: true})
	require.NoError(t, err)
	t.Cleanup(r.Close)
	return r
}

func TestMiniJinjaPercentFormattingHint(t *testing.T) {
	r := miniRenderer(t, true)
	for _, template := range []string{`{{ '%s' % 'app' }}`, `{{ '%d' % 42 }}`, `{{ '%s-%s' % ('a', 'b') }}`} {
		_, err := r.RenderString(template)
		require.ErrorContains(t, err, "cannot modulo string by ")
		require.ErrorContains(t, err, `{{ "%s" | format(name) }} instead of {{ "%s" % name }}`)
	}

	_, err := r.RenderString(`{{ 5 % 'app' }}`)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "Hint:")
}

func TestMiniJinjaExtensions(t *testing.T) {
	r := miniRenderer(t, true)
	tests := []struct{ name, template, want string }{
		{"base64", `{{ "Bär" | b64encode }} {{ "QsOkcg==" | b64decode }}`, "QsOkcg== Bär"},
		{"json", `{{ {'a': [1, true, none], 'b': '<😀:,', 'c': '"'} | to_json }}`, `{"a": [1, true, null], "b": "<\ud83d\ude00:,", "c": "\""}`},
		{"yaml", `{% set x = {'list': ["01", "foo\nbar"], 'flag': true} | to_yaml | from_yaml %}{{ x.list[0] }} {{ x.list[1] }} {{ x.flag }}`, "01 foo\nbar True"},
		{"sha256", `{{ 'test' | sha256(digest_len=6) }}`, "9f86d0"},
		{"slugify", `{{ 'Schöne &amp; lange Wörter' | slugify(separator='_', stopwords=['lange']) }}`, "schone_worter"},
		{"slugify options", `{{ 'Äpfel Birnen und Kirschen' | slugify(allow_unicode=true, lowercase=false, max_length=13, word_boundary=true, save_order=true) }}`, "Äpfel-Birnen"},
		{"get_var", `{% set l = [{"x.y": none}, {"x.y": "ok"}] %}{{ get_var(['missing', '$.l[1]["x.y"]'], 'default') }} {{ get_var('missing') }} {{ get_var('l[0]["x.y"]', 'default') }}`, "ok None None"},
		{"get_var wildcard", `{% set d = {'x':[{'k':"value"}]} %}{{ get_var('d.x[*].k') }}`, "value"},
		{"merge_dict", `{% set a = {'x':{'y':1}} %}{% set b = merge_dict(a, {'x':{'z':2}}) %}{{ a.x.z is defined }} {{ b.x.y }} {{ b.x.z }}`, "False 1 2"},
		{"update_dict", `{% set a = {'x':{'y':1}} %}{% set alias = a %}{{ update_dict(a, {'x':{'z':2}}) }}{{ alias.x.y }} {{ alias.x.z }}`, "1 2"},
		{"render", `{% set a = 42 %}{% set t = '{{ a }}' %}{{ render(t) }} {{ t | render }}`, "42 42"},
		{"debug_print", `begin{{ debug_print('hello') }}end`, "beginend"},
		{"images", `{{ images.get_image('nginx') }}`, "XXXXXbegin_get_image_eyJpbWFnZSI6ICJuZ2lueCJ9_end_get_imageXXXXX"},
		{"version", `{{ version.semver() }} {{ version.semver(allow_no_nums=true) }} {{ version.prefix('v', suffix='-rc') }} {{ version.number() }} {{ version.regex('.*') }}`, `semver(allow_no_nums=False) semver(allow_no_nums=True) prefix("v", suffix="-rc") number() regex(".*")`},
		{"time", `{% set t = time.parse_iso('2023-01-02T03:04:05.001234Z') %}{{ t }} {{ t.weekday() }} {{ t.hour() }} {{ t.minute() }} {{ t.second() }} {{ t.nanosecond() }}`, "2023-01-02T03:04:05.001234+00:00 0 3 4 5 1234000"},
		{"time arithmetic", `{% set t = time.parse_iso('2023-01-02T03:04:05Z').as_timezone('Europe/Berlin') %}{{ t.add(time.hour).subtract(time.minute) }} {{ t < t.add(time.second) }} {{ t == t.add(0) }}`, "2023-01-02T05:03:05+01:00 True True"},
		{"time now", `{{ time.now().weekday() >= 0 }} {{ time.utcnow().hour() < 24 }}`, "True True"},
		{"loop controls", `{% for i in range(5) %}{% if i == 1 %}{% continue %}{% endif %}{% if i == 3 %}{% break %}{% endif %}{{ i }}{% endfor %}`, "02"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Project variables named images must not hide the image helper.
			s, err := r.RenderString(tc.template, jinja2.WithGlobal("images", []string{"i1:vars"}))
			require.NoError(t, err)
			require.Equal(t, tc.want, s)
		})
	}
	_, err := r.RenderString(`{{ raise('expected failure') }}`)
	require.ErrorContains(t, err, "expected failure")
	_, err = r.RenderString(`{{ get_var('a[*]', 0) }}`, jinja2.WithGlobal("a", []int{1, 2}))
	require.ErrorContains(t, err, "single match")
	_, err = r.RenderString(`{{ render(t) }}`, jinja2.WithGlobal("t", `{{ render(t) }}`))
	require.ErrorContains(t, err, "nested template render limit")
}

func TestMiniJinjaStringReplace(t *testing.T) {
	r := miniRenderer(t, true)
	opts := []jinja2.Jinja2Opt{jinja2.WithGlobal("x", "ä-ä"), jinja2.WithGlobal("a", "ä"), jinja2.WithGlobal("b", "b")}
	for _, tc := range []struct{ template, want string }{
		{`{{ x.replace(a, b) }}`, "b-b"},
		{`{{ x.replace(a, b, 0) }}`, "ä-ä"},
		{`{{ x.replace(a, b, count=1) }}`, "b-ä"},
		{`{{ x.replace(a, b, -5).replace('-', '') }}`, "bb"},
		{`{{ 'ä'.replace('', '-') }}`, "-ä-"},
		{`{% macro replace() %}custom{% endmacro %}{% set d = {'replace': replace} %}{{ d.replace() }}`, "custom"},
	} {
		got, err := r.RenderString(tc.template, opts...)
		require.NoError(t, err, tc.template)
		require.Equal(t, tc.want, got, tc.template)
	}
	for _, tc := range []struct{ template, wantErr string }{
		{`{{ x.replace(a) }}`, "two positional string arguments"},
		{`{{ x.replace(0, b) }}`, "old must be a string"},
		{`{{ x.replace(a, b, 1.0) }}`, "count must be an integer"},
		{`{{ 42 .replace(a, b) }}`, "has no method named replace"},
		{`{{ x.unsupported() }}`, "has no method named unsupported"},
	} {
		_, err := r.RenderString(tc.template, opts...)
		require.ErrorContains(t, err, tc.wantErr, tc.template)
	}
}

func TestMiniJinjaStringMethods(t *testing.T) {
	r := miniRenderer(t, true)
	for _, tc := range []struct{ template, want string }{
		{`{{ ' ÄpFeL '.strip().lower() }}`, "äpfel"},
		{`{{ 'Straße'.upper() }}`, "STRASSE"},
		{`{{ 'ΟΣ İ'.lower() }}`, "ος i\u0307"},
		{`{{ 'ßTRAẞE'.capitalize() }}|{{ 'ΟΣ'.capitalize() }}|{{ ''.capitalize() }}`, "Sstraße|Ος|"},
		{`{{ ' ÄxÄ '.strip(' Ä') }}|{{ '--abc--'.lstrip('-') }}|{{ '--abc--'.rstrip('-') }}`, "x|abc--|--abc"},
		{`{{ '\u001fhi\u00a0'.strip(none) }}`, "hi"},
		{`{{ 'refs/heads/main'.removeprefix('refs/heads/').removesuffix('-dev') }}`, "main"},
		{`{{ 'foo-dev-dev'.removesuffix('-dev') }}`, "foo-dev"},
		{`{{ 'kluctl.yaml'.endswith(('.yml', '.yaml')) }} {{ 'kluctl.yaml'.startswith('yaml') }}`, "True False"},
		{`{{ '🙂äbc'.startswith('ä', 1, -1) }} {{ '🙂äbc'.endswith('b', none, -1) }} {{ 'ä'.startswith('', 2) }}`, "True True False"},
		{`{{ ' \t a\u00a0b\n c '.split() | to_json }}`, `["a", "b", "c"]`},
		{`{{ ' \t '.split() | to_json }} {{ ''.split(':') | to_json }}`, `[] [""]`},
		{`{{ ':a::b:'.split(sep=':', maxsplit=2) | to_json }}`, `["", "a", ":b:"]`},
		{`{{ ' a   b  c  '.split(maxsplit=1) | to_json }}`, `["a", "b  c  "]`},
		{`{{ ' a   b  c  '.rsplit(none, 1) | to_json }}`, `[" a   b", "c"]`},
		{`{{ ' a  '.split(maxsplit=0) | to_json }} {{ ' a  '.rsplit(maxsplit=0) | to_json }}`, `["a  "] [" a"]`},
		{`{{ 'a::b::c'.rsplit('::', 1) | to_json }}`, `["a::b", "c"]`},
		{`{{ '/'.join(['a', 'b']) }} {{ '-'.join('äö') }} {{ '-'.join([]) }}`, "a/b ä-ö "},
	} {
		got, err := r.RenderString(tc.template)
		require.NoError(t, err, tc.template)
		require.Equal(t, tc.want, got, tc.template)
	}
	for _, tc := range []struct{ template, wantErr string }{
		{`{{ 'abc'.lower(1) }}`, "expected at most 0 arguments"},
		{`{{ 'abc'.strip(chars='a') }}`, "takes no keyword arguments"},
		{`{{ 'abc'.strip(1) }}`, "chars must be a string"},
		{`{{ 'abc'.startswith(('d', 1)) }}`, "affix must be a string"},
		{`{{ 'abc'.endswith('c', 1.0) }}`, "string index must be an integer"},
		{`{{ 'abc'.split('') }}`, "empty separator"},
		{`{{ 'abc'.split(':', sep=':') }}`, "multiple values for argument"},
		{`{{ 'abc'.rsplit(maxsplit=none) }}`, "maxsplit must be an integer"},
		{`{{ '-'.join([1]) }}`, "join item must be a string"},
		{`{{ '-'.join(1) }}`, "requires an iterable"},
		{`{{ 42 .lower() }}`, "has no method named lower"},
	} {
		_, err := r.RenderString(tc.template)
		require.ErrorContains(t, err, tc.wantErr, tc.template)
	}
}

func TestDictMethodsAcrossRenderers(t *testing.T) {
	for _, engine := range []struct {
		name string
		mini bool
	}{
		{"Python Jinja2", false},
		{"MiniJinja", true},
	} {
		t.Run(engine.name, func(t *testing.T) {
			r, err := NewRenderer(t.Context(), RendererOptions{Strict: true, ExperimentalMiniJinja: engine.mini})
			require.NoError(t, err)
			t.Cleanup(r.Close)

			opts := jinja2.WithGlobal("d", map[string]any{"present": "value", "null": nil, "false": false})
			for _, tc := range []struct{ name, template, want string }{
				{"get", `{{ d.get('present', 'fallback') }}`, "value"},
				{"missing", `{{ d.get('missing', 'fallback') }} {{ d.get('missing') is none }}`, "fallback True"},
				{"null and false", `{{ d.get('null', 'fallback') is none }} {{ d.get('false', 'fallback') }}`, "True False"},
				{"undefined value", `{% set m = {'key': missing} %}{{ m.get('key', 'fallback') is undefined }}`, "True"},
				{"keys", `{{ {'a': 1, 'b': 2}.keys() | join(',') }}`, "a,b"},
				{"values", `{{ {'a': 1, 'b': 2}.values() | join(',') }}`, "1,2"},
				{"items", `{% for k, v in {'a': 1, 'b': 2}.items() %}{{ k }}={{ v }};{% endfor %}`, "a=1;b=2;"},
				{"empty", `{{ {}.keys() | list | to_json }} {{ {}.values() | list | to_json }} {{ {}.items() | list | to_json }}`, "[] [] []"},
				{"method name as key", `{% set m = {'get': 42, 'items': 7} %}{{ m.get('get') }} {{ m.get('items') }} {{ m.items() | list | length }}`, "42 7 2"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					got, err := r.RenderString(tc.template, opts)
					require.NoError(t, err)
					require.Equal(t, tc.want, got)
				})
			}

			for _, template := range []string{
				`{{ d.get() }}`,
				`{{ d.get('present', none, none) }}`,
				`{{ d.get(key='present') }}`,
				`{{ d.items(1) }}`,
				`{{ missing.keys() }}`,
			} {
				_, err := r.RenderString(template, opts)
				require.Error(t, err, template)
			}
		})
	}
}

func TestMiniJinjaDictMethodOrder(t *testing.T) {
	r := miniRenderer(t, true)
	got, err := r.RenderString(`{% set d = {'z': 1, 'a': 2} %}{{ d.keys() | to_json }} {{ d.values() | to_json }} {{ d.items() == (d | items) }}`)
	require.NoError(t, err)
	require.Equal(t, `["a", "z"] [2, 1] True`, got)
}

func TestMiniJinjaFiles(t *testing.T) {
	r := miniRenderer(t, true)
	dir := t.TempDir()
	write := func(name, contents string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0700))
		require.NoError(t, os.WriteFile(p, []byte(contents), 0600))
		return p
	}
	file := write("main.j2", `{% import './macros.j2' as m %}{{ m.test('import') }} {% include './nested/child.j2' %}`)
	write("macros.j2", `{% macro test(x) %}{{ x }}{% endmacro %}`)
	write("nested/child.j2", `{{ load_template('../loaded.j2', d={'b':2}) }} {{ load_template('./sibling.j2') }} {{ load_base64('./blob', width=4) }}`)
	write("nested/sibling.j2", `sibling`)
	write("nested/blob", "test\x00")
	write("loaded.j2", `{{ d.a }}:{{ d.b }}`)
	got, err := r.RenderFile(file, jinja2.WithSearchDir(dir), jinja2.WithGlobal("d", map[string]any{"a": 1}))
	require.NoError(t, err)
	require.Equal(t, "import 1:2 sibling dGVz\ndAA=", got)

	file = write("hash.j2", `hash: {{ load_sha256('./hash.j2', 8) }}`)
	got, err = r.RenderFile(file)
	require.NoError(t, err)
	require.Equal(t, "hash: "+fmt.Sprintf("%x", sha256.Sum256([]byte("hash: __self_sha256__")))[:8], got)

	_, err = r.RenderString(`{% include ` + fmt.Sprintf("%q", filepath.ToSlash(file)) + ` %}`)
	require.Error(t, err, "a template must not read absolute paths outside the search path")
	got, err = r.RenderString(`before{% include 'missing.j2' ignore missing %}after`, jinja2.WithSearchDir(dir))
	require.NoError(t, err)
	require.Equal(t, "beforeafter", got)
}

func TestMiniJinjaRenderAPI(t *testing.T) {
	r := miniRenderer(t, true)
	jobs := []*jinja2.RenderJob{{Template: "plain"}, {Template: "{{ missing }}"}, {Template: "{{ x }}"}}
	require.NoError(t, r.RenderStrings(jobs, jinja2.WithGlobal("x", "rendered")))
	require.Equal(t, "plain", *jobs[0].Result)
	require.ErrorContains(t, jobs[1].Error, "undefined")
	require.Equal(t, "rendered", *jobs[2].Result)

	x := struct{ Text string }{`{{ get_var('key') }}`}
	changed, err := r.RenderStruct(&x, jinja2.WithGlobal("key", "value"))
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, "value", x.Text)

	src, dst := t.TempDir(), t.TempDir()
	for name, contents := range map[string]string{
		".templateignore": "literal\n", "literal": "{{ missing }}", "rendered": "{{ 20 + 22 }}\r\n", "binary": "\x00\xff",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(src, name), []byte(contents), 0600))
	}
	require.NoError(t, r.RenderDirectory(src, dst, nil))
	for name, want := range map[string]string{"literal": "{{ missing }}", "rendered": "42", "binary": "\x00\xff"} {
		b, err := os.ReadFile(filepath.Join(dst, name))
		require.NoError(t, err)
		require.Equal(t, want, string(b))
	}

	got, err := miniRenderer(t, false).RenderString(`{{ missing.nested }}|{{ missing.nested | default('fallback') }}`)
	require.NoError(t, err)
	require.Equal(t, "|fallback", got)
}
