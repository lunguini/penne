package symbols

import (
	"fmt"
	"strings"
	"testing"
)

// longSource is a file of about lines lines in lang: Go, TypeScript or
// Python functions, or a component with as long a script and template.
func longSource(lang string, lines int) string {
	var b strings.Builder
	switch lang {
	case "go":
		b.WriteString("package p\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n")
		for i := 0; strings.Count(b.String(), "\n") < lines; i++ {
			fmt.Fprintf(&b, "\n// F%[1]d is one of\n// many.\nfunc F%[1]d(a, b int) (int, error) {\n\tfor i := range a {\n\t\tif i > b {\n\t\t\tfmt.Println(i, os.Args)\n\t\t} else {\n\t\t\tb += a * i\n\t\t}\n\t}\n\tswitch a {\n\tcase 1:\n\t\treturn b, nil\n\t}\n\tnames := []string{\n\t\t\"a\",\n\t\t\"b\",\n\t}\n\treturn len(names), nil\n}\n", i)
		}
	case "typescript":
		b.WriteString("import { api } from './api'\n")
		for i := 0; strings.Count(b.String(), "\n") < lines; i++ {
			fmt.Fprintf(&b, "\n/**\n * Loads %[1]d.\n */\nexport async function load%[1]d(\n  id: number,\n): Promise<number> {\n  if (id > %[1]d) {\n    return api.get({\n      id,\n    })\n  } else {\n    id = 1\n  }\n  try {\n    await api.put(`/a/${id}`)\n  } catch (e) {\n    console.log(\"no\", e)\n  }\n  return id\n}\n", i)
		}
	case "python":
		b.WriteString("import os\n")
		for i := 0; strings.Count(b.String(), "\n") < lines; i++ {
			fmt.Fprintf(&b, "\n\n# Loads one of\n# many.\ndef load%[1]d(\n    a,\n    b=1,\n):\n    \"\"\"Loads.\"\"\"\n    if a > %[1]d:\n        return {\n            \"a\": b,\n        }\n    else:\n        b += 1\n    for x in a:\n        print(x)\n    return [\n        b,\n    ]\n", i)
		}
	case "vue":
		b.WriteString("<script setup lang=\"ts\">\nimport { ref } from 'vue'\n")
		for i := 0; strings.Count(b.String(), "\n") < lines/2; i++ {
			fmt.Fprintf(&b, "\n// The items\n// of %[1]d.\nconst items%[1]d = ref<string[]>([])\nasync function load%[1]d(id: number) {\n  if (id > %[1]d) {\n    return api.get({\n      id,\n    })\n  }\n  return items%[1]d.value.map((x) => {\n    return x.trim()\n  })\n}\n", i)
		}
		b.WriteString("</script>\n\n<template>\n")
		for i := 0; strings.Count(b.String(), "\n") < lines; i++ {
			fmt.Fprintf(&b, "  <ul v-if=\"items%[1]d.length\">\n    <li v-for=\"x in items%[1]d\" :key=\"x\" :class=\"{\n      on: x === 'a',\n    }\">\n      {{ x }}\n    </li>\n  </ul>\n", i)
		}
		b.WriteString("</template>\n")
	}
	return b.String()
}

// BenchmarkInspect is a 5,000-line file's parse with its folds.
func BenchmarkInspect(b *testing.B) {
	for _, lang := range []string{"go", "vue"} {
		source := longSource(lang, 5000)
		b.Run(lang, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				Inspect(lang, source, 4)
			}
		})
	}
}

func BenchmarkIndentFolds(b *testing.B) {
	source := []byte(longSource("go", 100_000))
	b.ReportAllocs()
	for b.Loop() {
		indentFolds("go", source, 4)
	}
}
