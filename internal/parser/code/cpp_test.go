package code

import (
	"slices"
	"testing"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

var cppProject = map[string]string{
	"include/shape.h": `#pragma once
#include <string>
namespace geo {
// A shape that can be drawn.
class Shape {
public:
  virtual ~Shape() = default;
  virtual double area() const = 0;
  void draw();
};

class Circle : public Shape {
public:
  Circle(double r);
  double area() const override;
  static Circle unit();
private:
  double r_;
  Helper helper_;
};

class Helper {
public:
  double scale(double x);
};
}
`,
	"src/shape.cpp": `#include "shape.h"
#include <cmath>

namespace geo {
Circle::Circle(double r) : r_(clampRadius(r)) {}

double Circle::area() const {
  return helper_.scale(M_PI * r_ * r_);
}

Circle Circle::unit() { return Circle(1); }

void Shape::draw() {
  if (area() > 0) {
    std::printf("%f", area());
  }
}

double Helper::scale(double x) { return x; }

static double clampRadius(double r) { return r < 0 ? 0 : r; }
}
`,
	"src/main.cpp": `#include "shape.h"
#include <vector>
#include <memory>

int main(int argc, char** argv) {
  geo::Circle c(2);
  auto* p = new geo::Circle(3);
  std::vector<geo::Shape*> shapes{&c, p};
  for (auto* s : shapes) {
    s->draw();
  }
  auto u = geo::Circle::unit();
  u.area();
  switch (argc) {
  case 1:
    report(c.area());
    break;
  default:
    delete p;
  }
  return 0;
}

void report(double a) {}
`,
}

var cProject = map[string]string{
	"list.h": `#ifndef LIST_H
#define LIST_H
typedef struct node {
  int value;
  struct node *next;
} node;

/* Adds a value to the front. */
node *push(node *head, int value);
void print_all(const node *head);
#endif
`,
	"list.c": `#include <stdio.h>
#include <stdlib.h>
#include "list.h"

node *push(node *head, int value) {
  node *n = malloc(sizeof *n);
  n->value = value;
  n->next = head;
  return n;
}

void print_all(const node *head) {
  for (const node *n = head; n; n = n->next) {
    printf("%d\n", n->value);
  }
}
`,
	"main.c": `#include "list.h"

#define SQUARE(x) ((x) * (x))

int main(void) {
  node *head = NULL;
  for (int i = 0; i < 3; i++) {
    head = push(head, SQUARE(i));
  }
  print_all(head);
  return 0;
}
`,
}

func TestCppProject(t *testing.T) {
	g := link(t, cppProject)
	main := "r:src/main.cpp#main"
	if got, want := calls(g["src/main.cpp"], main), []string{
		"src/shape.cpp#Circle.Circle",            // geo::Circle c(2)
		"src/shape.cpp#Circle.Circle",            // new geo::Circle(3)
		"src/shape.cpp#Shape.draw loop possible", // s->draw(), s from a loop
		"src/shape.cpp#Circle.unit",              // geo::Circle::unit()
		"src/shape.cpp#Circle.area",              // u.area(), u from unit()
		"src/shape.cpp#Circle.area if case 1",    // c.area()
		"src/main.cpp#report if case 1",
	}; !slices.Equal(got, want) {
		t.Errorf("main calls\n got %q\nwant %q", got, want)
	}
	shape := g["src/shape.cpp"]
	for source, want := range map[string][]string{
		"Circle.Circle": {"src/shape.cpp#clampRadius"},   // in the initialiser list
		"Circle.area":   {"src/shape.cpp#Helper.scale"},  // helper_ is a field
		"Circle.unit":   {"src/shape.cpp#Circle.Circle"}, // Circle(1)
		"Shape.draw": {"src/shape.cpp#Circle.area possible", // area() without this->
			"src/shape.cpp#Circle.area if area() > 0 possible", "std.printf if area() > 0"},
	} {
		if got := calls(shape, "r:src/shape.cpp#"+source); !slices.Equal(got, want) {
			t.Errorf("%s calls\n got %q\nwant %q", source, got, want)
		}
	}
	header := g["include/shape.h"]
	if header.File.Language != "cpp" {
		t.Errorf("shape.h is %q, want cpp", header.File.Language)
	}
	if !hasEdge(header, "r:include/shape.h#Circle", Extends, "r:include/shape.h#Shape") {
		t.Error("Circle does not extend Shape")
	}
	// #include "shape.h" from src/ finds include/shape.h.
	for _, name := range []string{"src/main.cpp", "src/shape.cpp"} {
		if !hasEdge(g[name], "r:"+name, store.Imports, "r:include/shape.h") {
			t.Errorf("%s does not import include/shape.h", name)
		}
	}
	nodes := map[string]store.Node{}
	for _, n := range shape.Nodes {
		nodes[n.QualifiedName] = n
	}
	if n := nodes["Circle.area"]; n.Kind != "method" || n.StartLine != 7 || n.EndLine != 9 || n.Signature != "double Circle::area() const" {
		t.Errorf("Circle.area = %+v", n)
	}
	if n := nodes["clampRadius"]; n.Kind != "function" {
		t.Errorf("clampRadius = %+v", n)
	}
	if !hasEdge(shape, "r:src/shape.cpp", Defines, "r:src/shape.cpp#Circle.area") {
		t.Error("shape.cpp does not define Circle.area")
	}
	for _, n := range g["src/main.cpp"].Nodes {
		if n.Name == "main" && n.Entry != "main" {
			t.Errorf("main has entry %q", n.Entry)
		}
	}
}

func TestCProject(t *testing.T) {
	g := link(t, cProject)
	if got, want := calls(g["main.c"], "r:main.c#main"), []string{
		"main.c#SQUARE loop", "list.c#push loop", "list.c#print_all", // SQUARE is a macro
	}; !slices.Equal(got, want) {
		t.Errorf("main calls\n got %q\nwant %q", got, want)
	}
	if got, want := calls(g["list.c"], "r:list.c#print_all"), []string{"printf loop"}; !slices.Equal(got, want) {
		t.Errorf("print_all calls %q, want %q", got, want)
	}
	for name, g := range g {
		if g.File.Language != "c" {
			t.Errorf("%s is %q, want c", name, g.File.Language)
		}
	}
	var push, node store.Node
	for _, n := range g["list.c"].Nodes {
		if n.Name == "push" {
			push = n
		}
	}
	for _, n := range g["list.h"].Nodes {
		if n.Name == "node" {
			node = n
		}
	}
	if push.Doc != "Adds a value to the front." {
		t.Errorf("push has doc %q, want the one from list.h", push.Doc)
	}
	if node.Kind != "struct" || node.StartLine != 3 || node.EndLine != 6 {
		t.Errorf("node = %+v", node)
	}
	// A declaration in a header is not a second definition.
	if len(g["list.h"].Nodes) != 2 {
		t.Errorf("list.h has %d nodes, want the file and the struct", len(g["list.h"].Nodes))
	}
}

func TestCHeaders(t *testing.T) {
	for _, tt := range []struct{ source, want string }{
		{"int add(int a, int b);\n", "c"},
		{"typedef struct { int x; } point;\n", "c"},
		{"class A { public: int x; };\n", "cpp"},
		{"namespace n { int f(); }\n", "cpp"},
		{"template <typename T> T id(T x);\n", "cpp"},
		{"std::string name();\n", "cpp"},
	} {
		f, err := Parse("x.h", tt.source)
		if err != nil {
			t.Fatal(err)
		}
		if f.Language != tt.want {
			t.Errorf("%q is %q, want %q", tt.source, f.Language, tt.want)
		}
	}
	for name, want := range map[string]string{"a.c": "c", "a.H": "c", "a.cpp": "cpp", "a.cc": "cpp", "a.hpp": "cpp", "a.cxx": "cpp", "a.inl": "cpp"} {
		if got := Language(name); got != want {
			t.Errorf("Language(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestCIncludes(t *testing.T) {
	g := link(t, map[string]string{
		"app/main.c":             "#include <lib/util.h>\n#include \"../outside.h\"\n#include \"config.h\"\n#include \"missing.h\"\n#include <stdio.h>\n",
		"app/include/lib/util.h": "int util(void);\n",
		"a/config.h":             "int a;\n",
		"b/config.h":             "int b;\n",
	})
	var imports []string
	for _, e := range g["app/main.c"].Edges {
		if e.Relation == store.Imports {
			imports = append(imports, e.Target)
		}
	}
	// config.h is in two folders, neither next to main.c, so it is not linked.
	if want := []string{"r:app/include/lib/util.h"}; !slices.Equal(imports, want) {
		t.Errorf("imports %q, want %q", imports, want)
	}
}

// A folder of separate small programs, as in a course, has a main and the
// same helper names in many files. Each file calls its own.
func TestCSeparatePrograms(t *testing.T) {
	g := link(t, map[string]string{
		"ex1.c": "int swap(int *a, int *b) { return 0; }\nint main(void) { swap(0, 0); }\n",
		"ex2.c": "int swap(int *a, int *b) { return 1; }\nint main(void) { swap(0, 0); }\n",
		"ex3.c": "int main(void) { swap(0, 0); }\n",
	})
	for name, want := range map[string]string{"ex1.c": "ex1.c#swap", "ex2.c": "ex2.c#swap", "ex3.c": "swap"} {
		if got := calls(g[name], "r:"+name+"#main"); !slices.Equal(got, []string{want}) {
			t.Errorf("%s calls %q, want %q", name, got, want)
		}
	}
}

func TestCppLambdasAndLoops(t *testing.T) {
	g := link(t, map[string]string{"a.cpp": `void work(int);
void check(int);
void run(int n) {
  for (int i = 0; check(i), i < n; i++) {
    work(i);
  }
  auto later = [&](int x) { work(x); };
  std::thread t(later, 1);
}
`})
	if got, want := calls(g["a.cpp"], "r:a.cpp#run"), []string{
		"check loop", "work loop", "work callback",
	}; !slices.Equal(got, want) {
		t.Errorf("run calls\n got %q\nwant %q", got, want)
	}
}

func hasEdge(g store.FileGraph, source string, relation store.Relation, target string) bool {
	for _, e := range g.Edges {
		if e.Source == source && e.Relation == relation && e.Target == target {
			return true
		}
	}
	return false
}
