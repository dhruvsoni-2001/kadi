package code

import (
	"slices"
	"strings"
	"testing"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

// A Next.js frontend that reaches a NestJS backend, which reaches a database
// through Prisma: the shape of many web applications.
var fullStack = map[string]string{
	"frontend/src/lib/api.ts": `export const BACKEND_URL = process.env.BACKEND_URL ?? "http://127.0.0.1:3000/api/v1";

export async function backendFetch<T>(path: string, { body, ...init }: Options = {}): Promise<T> {
  const method = (init.method ?? "GET").toUpperCase();
  const answer = await fetch(` + "`${BACKEND_URL}${path}`" + `, { method, body: JSON.stringify(body) });
  return answer.json();
}
`,
	"frontend/src/app/api/auth/login/route.ts": `import { backendFetch } from "@/lib/api";

export async function POST(request: Request) {
  const { email } = await request.json();
  return backendFetch("/auth/login", { method: "POST", body: { email } });
}
`,
	"frontend/src/components/login-form.tsx": `export function LoginForm() {
  async function handleSubmit() {
    await fetch("/api/auth/login", { method: "POST" });
  }
  return null;
}
`,
	"frontend/src/features/tasks.ts": `import { backendFetch } from "@/lib/api";

const base = (projectId: string, rest: string) => ` + "`/projects/${encodeURIComponent(projectId)}/${rest}`" + `;

async function call(path: string, method: "POST" | "DELETE") {
  return backendFetch(path, { method });
}

export const loadTask = (id: string) => backendFetch(` + "`/tasks/${id}`" + `);
export const removeTask = (projectId: string, id: string) => call(base(projectId, ` + "`tasks/${id}`" + `), "DELETE");
export const unknown = (path: string) => backendFetch(path);
`,
	"backend/src/main.ts": `async function bootstrap() {
  const app = await NestFactory.create(AppModule);
  app.setGlobalPrefix('api/v1');
}
`,
	"backend/src/auth/auth.controller.ts": `import { Controller, Post, Body } from '@nestjs/common';
import { AuthService } from './auth.service';

@Controller('auth')
export class AuthController {
  constructor(private authService: AuthService) {}

  /** Signs in. */
  @Post('login')
  login(@Body() dto: LoginDto) {
    return this.authService.login(dto);
  }
}
`,
	"backend/src/tasks/tasks.controller.ts": `@Controller()
export class TasksController {
  @Get('tasks/:id')
  one(@Param('id') id: string) {}

  @Delete('projects/:projectId/tasks/:id')
  remove() {}
}
`,
	"backend/src/auth/auth.service.ts": `import { PrismaService } from '../database/prisma.service';

export class AuthService {
  constructor(private prisma: PrismaService) {}

  async login(dto: LoginDto) {
    const user = await this.prisma.user.findUnique({ where: { email: dto.email } });
    await this.prisma.$transaction(async (tx) => {
      await tx.auditLog.create({ data: {} });
    });
    return user;
  }
}
`,
	"backend/src/database/prisma.service.ts": `import { PrismaClient } from '@prisma/client';

export class PrismaService extends PrismaClient {}
`,
	"backend/prisma/schema.prisma": `datasource db {
  provider = "postgresql"
  url      = env("DATABASE_URL")
}

/// Someone who can sign in.
model User {
  id    String     @id
  logs  AuditLog[]
  @@map("users")
}

model AuditLog {
  id     String @id
  user   User   @relation(fields: [userId], references: [id])
  userId String
}

enum Role {
  ADMIN
}
`,
}

func TestFullStackChain(t *testing.T) {
	g := link(t, fullStack)
	nest := "backend/src/auth/auth.controller.ts#route POST /api/v1/auth/login"
	next := "frontend/src/app/api/auth/login/route.ts#route POST /api/auth/login"
	for _, tt := range []struct{ file, source, want string }{
		// The browser posts to the Next.js route.
		{"frontend/src/components/login-form.tsx", "LoginForm.handleSubmit", next + " possible"},
		// The Next.js route is the function POST in route.ts.
		{"frontend/src/app/api/auth/login/route.ts", "route POST /api/auth/login", "frontend/src/app/api/auth/login/route.ts#POST"},
		// backendFetch adds /api/v1, as NestJS does with setGlobalPrefix.
		{"frontend/src/app/api/auth/login/route.ts", "POST", nest + " possible"},
		{"backend/src/auth/auth.controller.ts", "route POST /api/v1/auth/login", "backend/src/auth/auth.controller.ts#AuthController.login"},
		{"backend/src/auth/auth.service.ts", "AuthService.login", "backend/prisma/schema.prisma#User"},
		// tx is not known to be Prisma's client.
		{"backend/src/auth/auth.service.ts", "AuthService.login", "backend/prisma/schema.prisma#AuditLog callback possible"},
		{"frontend/src/features/tasks.ts", "loadTask", "backend/src/tasks/tasks.controller.ts#route GET /api/v1/tasks/:id possible"},
		// The address comes from base() and the method from call()'s caller.
		{"frontend/src/features/tasks.ts", "removeTask",
			"backend/src/tasks/tasks.controller.ts#route DELETE /api/v1/projects/:projectId/tasks/:id possible"},
	} {
		if got := calls(g[tt.file], "r:"+tt.file+"#"+tt.source); !slices.Contains(got, tt.want) {
			t.Errorf("%s calls\n got %q\nwant %q among them", tt.source, got, tt.want)
		}
	}
	// fetch itself is replaced by the route, while backendFetch stays.
	if got := calls(g["frontend/src/components/login-form.tsx"], "r:frontend/src/components/login-form.tsx#LoginForm.handleSubmit"); slices.Contains(got, "fetch") {
		t.Errorf("handleSubmit still calls fetch: %q", got)
	}
	if got := calls(g["frontend/src/app/api/auth/login/route.ts"], "r:frontend/src/app/api/auth/login/route.ts#POST"); !slices.Contains(got, "frontend/src/lib/api.ts#backendFetch") {
		t.Errorf("POST no longer calls backendFetch: %q", got)
	}
	// Inside backendFetch the address is not known, and an unknown path is not
	// matched to anything.
	for _, source := range []string{"frontend/src/lib/api.ts#backendFetch", "frontend/src/features/tasks.ts#unknown"} {
		file, _, _ := strings.Cut(source, "#")
		for _, c := range calls(g[file], "r:"+source) {
			if strings.Contains(c, "#route ") {
				t.Errorf("%s links to %s", source, c)
			}
		}
	}

	routes := map[string]store.Node{}
	for _, fg := range g {
		for _, n := range fg.Nodes {
			if n.Kind == "route" {
				routes[n.Name] = n
			}
		}
	}
	if n := routes["POST /api/v1/auth/login"]; n.Doc != "Signs in." || n.StartLine != 10 {
		t.Errorf("Nest route = %+v", n)
	}
	for _, name := range []string{"POST /api/auth/login", "GET /api/v1/tasks/:id", "DELETE /api/v1/projects/:projectId/tasks/:id"} {
		if _, ok := routes[name]; !ok {
			t.Errorf("no route %s; have %v", name, routes)
		}
	}
	for _, fg := range g {
		for _, n := range fg.Nodes {
			if n.QualifiedName == "AuthController.login" && n.Entry != "route" {
				t.Errorf("AuthController.login has entry %q", n.Entry)
			}
		}
	}
}

func TestPrismaSchema(t *testing.T) {
	secret := map[string]string{"schema.prisma": `datasource db {
  provider = "mysql"
  url      = "mysql://admin:hunter2@db.example.com/app"
}
model Post {
  id Int @id
}
`}
	g := link(t, fullStack)["backend/prisma/schema.prisma"]
	nodes := map[string]store.Node{}
	for _, n := range g.Nodes {
		nodes[n.Name] = n
	}
	if n := nodes["db"]; n.Kind != "database" || n.Signature != "datasource db (postgresql)" ||
		n.Doc != "A postgresql database; its address is in the setting DATABASE_URL." {
		t.Errorf("db = %+v", n)
	}
	if n := nodes["User"]; n.Kind != "table" || n.Doc != "Someone who can sign in.\nIn the database: users" || n.StartLine != 7 || n.EndLine != 11 {
		t.Errorf("User = %+v", n)
	}
	if n := nodes["Role"]; n.Kind != "enum" {
		t.Errorf("Role = %+v", n)
	}
	for _, e := range []struct {
		source   string
		relation store.Relation
		target   string
	}{
		{"User", StoredIn, "db"}, {"AuditLog", StoredIn, "db"}, {"User", References, "AuditLog"}, {"AuditLog", References, "User"},
	} {
		if !hasEdge(g, "r:backend/prisma/schema.prisma#"+e.source, e.relation, "r:backend/prisma/schema.prisma#"+e.target) {
			t.Errorf("no %s %s %s", e.source, e.relation, e.target)
		}
	}

	// An address written in the schema may hold a password, so it is never kept.
	for _, n := range link(t, secret)["schema.prisma"].Nodes {
		if strings.Contains(n.Doc+n.Signature, "hunter2") || strings.Contains(n.Doc+n.Signature, "example.com") {
			t.Errorf("the address is kept in %+v", n)
		}
	}
}

func TestExpressAndPythonRoutes(t *testing.T) {
	g := link(t, map[string]string{
		"server/app.js": `const app = express();
function listUsers(req, res) {}
app.get("/users", auth, listUsers);
app.post("/users/:id/avatar", (req, res) => { save(req); });
`,
		"api/main.py": `from fastapi import FastAPI
app = FastAPI()

@app.get("/items/{item_id}")
def read_item(item_id: int):
    return {}

@app.route("/legacy", methods=["POST"])
def legacy():
    pass
`,
		"web/client.js": `import axios from "axios";
export async function load(id) {
  await fetch("/users");
  await axios.post(` + "`/users/${id}/avatar`" + `);
  await fetch(` + "`/items/${id}`" + `);
  await fetch("/legacy", { method: "POST" });
  await fetch("https://api.example.com/users");
  await fetch("/nothing/here");
}
`,
	})
	if got, want := calls(g["web/client.js"], "r:web/client.js#load"), []string{
		"server/app.js#route GET /users possible",
		"server/app.js#route POST /users/:id/avatar possible",
		"api/main.py#route GET /items/{item_id} possible",
		"api/main.py#route POST /legacy possible",
		"fetch", // the same path on another computer
		"fetch",
	}; !slices.Equal(got, want) {
		t.Errorf("load calls\n got %q\nwant %q", got, want)
	}
	// The last function passed handles the route; the ones before are middleware.
	if got := calls(g["server/app.js"], "r:server/app.js#route GET /users"); !slices.Equal(got, []string{"server/app.js#listUsers"}) {
		t.Errorf("GET /users calls %q", got)
	}
}

func TestRequestMatching(t *testing.T) {
	l := &linker{repo: "r"}
	f := &File{Path: "x.ts"}
	for _, r := range []struct{ method, address string }{
		{"GET", "/api/v1/tasks/:id"}, {"GET", "/api/v1/tasks/:id/url"}, {"GET", "/projects/[slug]/files/[id]"},
		{"GET", "/docs/[...path]"}, {"ANY", "/api/hooks"}, {"GET", "/api/sync"}, {"GET", "/api/v1"},
	} {
		l.routes = append(l.routes, &route{method: r.method, address: r.address, parts: routeParts(r.address), file: f})
	}
	for _, tt := range []struct {
		address, method string
		want            []string
	}{
		{"/api/v1/tasks/12", "GET", []string{"GET /api/v1/tasks/:id"}},
		{"http://localhost:3000/api/v1/tasks/" + unknownMark + "?full=1", "", []string{"GET /api/v1/tasks/:id"}},
		{"https://api.github.com/api/v1/tasks/1", "GET", nil},
		{unknownMark + "/api/v1/tasks/1", "GET", []string{"GET /api/v1/tasks/:id"}},
		{"/tasks/" + unknownMark, "GET", []string{"GET /api/v1/tasks/:id"}}, // the base address adds /api/v1
		{"/files/" + unknownMark + "/url", "GET", nil},                      // parts that can be anything don't line up by chance
		{"/docs/a/b/c", "GET", []string{"GET /docs/[...path]"}},
		{"/api/hooks", "DELETE", []string{"ANY /api/hooks"}},
		{"/api/v1/tasks/12", "POST", nil},
		{"/api/v1" + unknownMark, "GET", nil}, // /api/v1${path} may be anything
		{unknownMark, "GET", nil},
	} {
		var got []string
		for _, r := range l.matchRoutes(tt.address, tt.method) {
			got = append(got, r.name())
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%q %s matches %q, want %q", tt.address, tt.method, got, tt.want)
		}
	}
}

func TestNextRoutes(t *testing.T) {
	for name, want := range map[string]string{
		"app/api/auth/login/route.ts":                  "/api/auth/login",
		"app/frontend/src/app/api/auth/login/route.ts": "/api/auth/login", // the project is in a folder named app
		"src/app/(app)/projects/[slug]/route.ts":       "/projects/[slug]",
		"frontend/src/app/@modal/_private/x/route.js":  "/x",
		"pages/api/users/index.ts":                     "/api/users",
		"pages/api/users/[id].ts":                      "/api/users/[id]",
		"app/page.tsx":                                 "",
		"src/routes/route.ts":                          "",
	} {
		if got := nextRoute(name); got != want {
			t.Errorf("nextRoute(%q) = %q, want %q", name, got, want)
		}
	}
}
