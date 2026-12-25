package symbols

import (
	"cmp"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/buffer"
)

// What a change to Go code has to know for certain is read with Go's own
// parser: the outline's stops at a time limit on a slow machine, and a
// declaration missed there breaks the build.

// goFile is source as far as it parses, a text being typed among them.
type goFile struct {
	*ast.File
	set *token.FileSet
}

func readGo(source string) (goFile, bool) {
	set := token.NewFileSet()
	file, _ := parser.ParseFile(set, "", source, parser.SkipObjectResolution|parser.AllErrors)
	return goFile{file, set}, file != nil
}

func (f goFile) pos(p token.Pos) buffer.Pos {
	at := f.set.PositionFor(p, false)
	return buffer.Pos{Line: at.Line - 1, Col: at.Column - 1}
}

// GoMethod is a method as a Go file declares it.
type GoMethod struct {
	Of       string // Logger.Logf
	Abstract bool   // an interface's
}

// GoMethods is where a Go file declares methods.
func GoMethods(source string) map[buffer.Pos]GoMethod {
	out := map[buffer.Pos]GoMethod{}
	file, ok := readGo(source)
	if !ok {
		return out
	}
	in := map[*ast.InterfaceType]string{}
	ast.Inspect(file.File, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			if n.Recv != nil && len(n.Recv.List) == 1 {
				out[file.pos(n.Name.Pos())] = GoMethod{Of: cmp.Or(baseName(n.Recv.List[0].Type), "type") + "." + n.Name.Name}
			}
		case *ast.TypeSpec:
			if t, ok := n.Type.(*ast.InterfaceType); ok {
				in[t] = n.Name.Name
			}
		case *ast.InterfaceType:
			for _, m := range n.Methods.List {
				for _, name := range m.Names {
					out[file.pos(name.Pos())] = GoMethod{cmp.Or(in[n], "interface") + "." + name.Name, true}
				}
			}
		}
		return true
	})
	return out
}

// baseName is the name of a type without its star and its type arguments
// ("": it has none here).
func baseName(t ast.Expr) string {
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
		case *ast.ParenExpr:
			t = x.X
		case *ast.IndexExpr:
			t = x.X
		case *ast.IndexListExpr:
			t = x.X
		case *ast.Ident:
			return x.Name
		default:
			return ""
		}
	}
}

// GoZeros is what the function around at gives back when it gives nothing:
// the zero value of each result, "nil" for an error too, whose place among
// them is failed (-1: it returns none; the last, of several). kindOf is the
// kind of a type this file does not declare, by the path of its package as
// imported ("": the file's own) and its name ("": not known). ok is false
// outside a function.
func GoZeros(source string, at buffer.Pos, kindOf func(from, name string) string) (zeros []string, failed int, ok bool) {
	file, ok := readGo(source)
	if !ok {
		return nil, -1, false
	}
	var fn *ast.FuncType
	params := map[string]bool{} // the type parameters
	declared := map[string]ast.Expr{}
	name := func(fields *ast.FieldList) {
		if fields != nil {
			for _, f := range fields.List {
				for _, n := range f.Names {
					params[n.Name] = true
				}
			}
		}
	}
	holds := func(n ast.Node) bool {
		from, to := file.pos(n.Pos()), file.pos(n.End())
		return !at.Less(from) && !to.Less(at)
	}
	ast.Inspect(file.File, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.TypeSpec:
			declared[n.Name.Name] = n.Type
		case *ast.FuncDecl:
			if n.Body == nil || !holds(n.Body) {
				return false
			}
			fn = n.Type
			name(n.Type.TypeParams)
			if n.Recv != nil && len(n.Recv.List) == 1 {
				ast.Inspect(n.Recv.List[0].Type, func(r ast.Node) bool {
					switch r := r.(type) {
					case *ast.IndexExpr:
						params[types.ExprString(r.Index)] = true
					case *ast.IndexListExpr:
						for _, i := range r.Indices {
							params[types.ExprString(i)] = true
						}
					}
					return true
				})
			}
		case *ast.FuncLit:
			if n.Body != nil && holds(n.Body) {
				fn = n.Type
			}
		}
		return true
	})
	if fn == nil {
		return nil, -1, false
	}
	failed = -1
	if fn.Results == nil {
		return nil, failed, true
	}
	for _, f := range fn.Results.List {
		zero := zeroOf(f.Type, params, declared, func(name string) string {
			pkg, one, qualified := strings.Cut(name, ".")
			if !qualified {
				return kindOf("", name)
			}
			for _, i := range file.Imports {
				from := strings.Trim(i.Path.Value, "\"`")
				if i.Name != nil && i.Name.Name == pkg || i.Name == nil && path.Base(from) == pkg {
					return kindOf(from, one)
				}
			}
			return ""
		})
		for range max(len(f.Names), 1) {
			if t, is := f.Type.(*ast.Ident); is && t.Name == "error" {
				failed = len(zeros)
			}
			zeros = append(zeros, zero)
		}
	}
	return zeros, failed, true
}

var (
	goNumbers = strings.Fields("int int8 int16 int32 int64 uint uint8 uint16 uint32 uint64 uintptr byte rune float32 float64 complex64 complex128 time.Duration time.Month time.Weekday os.FileMode fs.FileMode reflect.Kind")
	goNils    = strings.Fields("error any context.Context context.CancelFunc io.Reader io.Writer io.Closer io.ReadCloser io.WriteCloser io.ReadWriter io.ReadWriteCloser io.Seeker io.ReadSeeker io.ReaderAt fs.FS fs.File fs.FileInfo fs.DirEntry os.FileInfo os.DirEntry os.Signal net.Conn net.Listener net.Addr net.Error http.Handler http.HandlerFunc http.ResponseWriter http.RoundTripper hash.Hash reflect.Type unsafe.Pointer")
	goStructs = strings.Fields("time.Time sync.Mutex sync.RWMutex sync.WaitGroup sync.Once bytes.Buffer strings.Builder url.URL http.Request http.Response http.Client http.Server big.Int reflect.Value")
)

// zeroOf is the zero value of t as it is written. What t is may not be
// known, a name of another package's: *new(T) is right for any.
func zeroOf(t ast.Expr, params map[string]bool, declared map[string]ast.Expr, kindOf func(string) string) string {
	written := types.ExprString(t)
	seen := map[string]bool{}
	for {
		switch x := t.(type) {
		case *ast.ParenExpr:
			t = x.X
			continue
		case *ast.StarExpr, *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.InterfaceType:
			return "nil"
		case *ast.ArrayType:
			if x.Len == nil {
				return "nil"
			}
			return written + "{}"
		case *ast.StructType:
			return written + "{}"
		case *ast.IndexExpr, *ast.IndexListExpr, *ast.Ident, *ast.SelectorExpr:
			name := baseName(x)
			if s, ok := x.(*ast.SelectorExpr); ok {
				name = types.ExprString(s)
			}
			if params[name] {
				return "*new(" + written + ")"
			}
			if in := declared[name]; in != nil && !seen[name] {
				seen[name] = true
				t = in
				continue
			}
			switch {
			case slices.Contains(goNumbers, name):
				return "0"
			case name == "string":
				return `""`
			case name == "bool":
				return "false"
			case slices.Contains(goNils, name):
				return "nil"
			case slices.Contains(goStructs, name):
				return written + "{}"
			}
			switch kindOf(name) {
			case KindStruct:
				return written + "{}"
			case KindInterface:
				return "nil"
			}
		}
		return "*new(" + written + ")"
	}
}

// GoName is what a name in a Go file refers to, as far as the file alone
// says: Declared, a place in it; else From, the import path of the package
// that has it ("" the file's own package); or Member, a field or method of a
// type that is not in the file, whose name may be many types'.
type GoName struct {
	Name     string
	Declared buffer.Pos
	Here     bool // Declared is set
	From     string
	Member   bool
}

// GoNameAt is the name at at. ok is false where there is none, for Go's own
// (len, string) and for a package's name.
func GoNameAt(source string, at buffer.Pos) (GoName, bool) {
	file, ok := readGo(source)
	if !ok {
		return GoName{}, false
	}
	info := types.Info{Uses: map[*ast.Ident]types.Object{}, Defs: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
	config := types.Config{Error: func(error) {}, Importer: noImports{}, FakeImportC: true}
	_, _ = config.Check("p", file.set, []*ast.File{file.File}, &info) // of a file alone, much is unknown

	var name *ast.Ident
	var in ast.Node // what name is a part of
	var above []ast.Node
	ast.Inspect(file.File, func(n ast.Node) bool {
		if n == nil {
			above = above[:len(above)-1]
			return true
		}
		if id, is := n.(*ast.Ident); is && name == nil {
			if from, to := file.pos(id.Pos()), file.pos(id.End()); !at.Less(from) && !to.Less(at) {
				name, in = id, above[len(above)-1]
			}
		}
		above = append(above, n)
		return true
	})
	if name == nil {
		return GoName{}, false
	}
	out := GoName{Name: name.Name}
	object := info.Uses[name]
	if object == nil {
		object = info.Defs[name]
	}
	if _, is := object.(*types.PkgName); is {
		return GoName{}, false
	}
	if object != nil {
		out.Declared, out.Here = file.pos(object.Pos()), object.Pos().IsValid()
		return out, out.Here
	}
	switch in := in.(type) {
	case *ast.SelectorExpr:
		if in.Sel != name {
			break
		}
		if x, is := in.X.(*ast.Ident); is {
			if pkg, is := info.Uses[x].(*types.PkgName); is {
				out.From = pkg.Imported().Path()
				return out, true
			}
		}
		out.Member = true
	case *ast.KeyValueExpr:
		out.Member = in.Key == name
	}
	return out, types.Universe.Lookup(name.Name) == nil || out.Member
}

// noImports says of no package what is in it.
type noImports struct{}

func (noImports) Import(string) (*types.Package, error) { return nil, errors.New("not read") }
