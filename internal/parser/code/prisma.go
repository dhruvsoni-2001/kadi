package code

import (
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// Relations between the tables of a database and the database itself.
const (
	StoredIn   store.Relation = "STORED_IN"  // from a table to its database
	References store.Relation = "REFERENCES" // from a table to one it points to
)

// A Prisma schema names the tables of a database and the database itself.
// Code reaches a table through the client, as prisma.user.findUnique().
var (
	prismaBlock    = regexp.MustCompile(`^\s*(model|view|enum|type|datasource)\s+(\w+)\s*\{`)
	prismaField    = regexp.MustCompile(`^\s*(\w+)\s+(\w+)(\[\])?\??`)
	prismaProvider = regexp.MustCompile(`^\s*provider\s*=\s*"([^"]*)"`)
	prismaURL      = regexp.MustCompile(`^\s*url\s*=\s*(.*)`)
	prismaEnv      = regexp.MustCompile(`env\(\s*"(\w+)"\s*\)`)
	prismaMap      = regexp.MustCompile(`^\s*@@map\(\s*(?:name:\s*)?"([^"]*)"`)
)

// prismaOps are what the Prisma client does with a table.
var prismaOps = map[string]bool{"findUnique": true, "findUniqueOrThrow": true, "findFirst": true, "findFirstOrThrow": true,
	"findMany": true, "create": true, "createMany": true, "createManyAndReturn": true, "update": true, "updateMany": true,
	"updateManyAndReturn": true, "upsert": true, "delete": true, "deleteMany": true, "count": true, "aggregate": true, "groupBy": true}

// parsePrisma reads a Prisma schema without Tree-sitter, as its form is simple.
// It never keeps the address of a database, which may hold a password.
func parsePrisma(f *File, source string) {
	lines := strings.Split(source, "\n")
	var docs []string
	for i := 0; i < len(lines); i++ {
		text := strings.TrimSpace(lines[i])
		if doc, ok := strings.CutPrefix(text, "///"); ok {
			docs = append(docs, strings.TrimSpace(doc))
			continue
		}
		m := prismaBlock.FindStringSubmatch(lines[i])
		if m == nil {
			if text != "" && !strings.HasPrefix(text, "//") {
				docs = nil
			}
			continue
		}
		kind := map[string]string{"model": "table", "view": "view", "enum": "enum", "type": "type", "datasource": "database"}[m[1]]
		d := &def{file: f, name: m[2], qualified: m[2], kind: kind, start: i + 1, end: i + 1, fields: map[string]*expr{},
			signature: m[1] + " " + m[2], doc: strings.Join(docs, "\n")}
		docs = nil
		var provider, address, table string
		for i++; i < len(lines); i++ {
			line := lines[i]
			if strings.HasPrefix(strings.TrimSpace(line), "}") {
				break
			}
			switch {
			case kind == "database" && prismaProvider.MatchString(line):
				provider = prismaProvider.FindStringSubmatch(line)[1]
			case kind == "database" && prismaURL.MatchString(line):
				if env := prismaEnv.FindStringSubmatch(line); env != nil {
					address = "its address is in the setting " + env[1]
				} else {
					address = "its address is written in the schema"
				}
			case prismaMap.MatchString(line):
				table = prismaMap.FindStringSubmatch(line)[1]
			case kind == "table" || kind == "view" || kind == "type":
				if field := prismaField.FindStringSubmatch(line); field != nil {
					d.fields[field[1]] = &expr{kind: exprName, name: field[2]}
				}
			}
		}
		d.end = min(i+1, len(lines))
		switch {
		case kind == "database":
			about := []string{}
			if provider != "" {
				d.signature += " (" + provider + ")"
				about = append(about, "A "+provider+" database")
			}
			if address != "" {
				about = append(about, address)
			}
			if len(about) > 0 && d.doc == "" {
				d.doc = strings.Join(about, "; ") + "."
			}
		case table != "":
			d.doc = strings.TrimSpace(d.doc + "\nIn the database: " + table)
		}
		if f.byName[d.qualified] == nil {
			f.byName[d.qualified] = d
			f.defs = append(f.defs, d)
		}
	}
}

// prismaName is how the client names a model: User is prisma.user.
func prismaName(model string) string {
	r, size := utf8.DecodeRuneInString(model)
	return string(unicode.ToLower(r)) + model[size:]
}

func (l *linker) addPrisma(f *File) {
	for _, d := range f.defs {
		switch d.kind {
		case "table", "view":
			l.models[prismaName(d.name)] = d
		case "database":
			l.databases = append(l.databases, d)
		}
	}
}

// prismaModel returns the table that c uses through the Prisma client, as
// in this.prisma.user.findUnique(). It is certain only when the client is
// known to be Prisma's.
func (l *linker) prismaModel(c *call, v value) (*def, store.Certainty) {
	if len(l.models) == 0 || c.fun.kind != exprField || !prismaOps[c.fun.name] || c.fun.x.kind != exprField {
		return nil, ""
	}
	d := l.models[c.fun.x.name]
	if d == nil {
		return nil, ""
	}
	if v.kind == isExternal && strings.Contains(v.name, "PrismaClient") || strings.Contains(strings.ToLower(c.text), "prisma") {
		return d, store.Certain
	}
	return d, store.Possible
}

// prismaGraph links each table to its database and to the tables it points to.
func (l *linker) prismaGraph(f *File, add func(string, store.Relation, string, store.Edge)) {
	var database *def
	for _, d := range l.databases {
		if d.file == f || database == nil && path.Dir(d.file.Path) == path.Dir(f.Path) {
			database = d
		}
	}
	if database == nil && len(l.databases) == 1 {
		database = l.databases[0]
	}
	for _, d := range f.defs {
		if d.kind != "table" && d.kind != "view" {
			continue
		}
		key := defKey(l.repo, d)
		if database != nil {
			add(key, StoredIn, defKey(l.repo, database), store.Edge{Line: d.start})
		}
		seen := map[*def]bool{d: true}
		for _, name := range slices.Sorted(maps.Keys(d.fields)) {
			if other := l.models[prismaName(d.fields[name].name)]; other != nil && other.name == d.fields[name].name && !seen[other] {
				seen[other] = true
				add(key, References, defKey(l.repo, other), store.Edge{Line: d.start})
			}
		}
	}
}
