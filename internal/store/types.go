package store

// Relation is the kind of link between two nodes. Parsers may add their own.
type Relation string

// Relations that the store's order queries use.
const (
	Calls   Relation = "CALLS"
	Imports Relation = "IMPORTS"
)

// Timing says when a call runs compared with the code around it.
type Timing string

const (
	Now        Timing = "now"        // runs in sequence; the default
	Deferred   Timing = "deferred"   // runs when the function ends
	Concurrent Timing = "concurrent" // runs at the same time, in no fixed order
	Callback   Timing = "callback"   // runs later, if something triggers it
)

// Certainty says how sure kadi is that a link is real.
type Certainty string

const (
	Certain  Certainty = "certain"  // the code states it; the default
	Possible Certainty = "possible" // inferred, such as a call through an interface
	Observed Certainty = "observed" // seen in a real run
)

// File is an indexed file. Repo and Path identify it.
type File struct {
	Repo     string
	Path     string // relative to the repository, with forward slashes
	Hash     string // to detect changes; the caller decides what it covers
	Language string
	Size     int64
	Level    int // how much detail was extracted, from 0 (file only) to 3
}

// Node is one thing in the graph, such as a function, route or document section.
type Node struct {
	// Key identifies the node across the whole graph. It must stay the same
	// when the file is indexed again, so it must not contain line numbers.
	Key           string
	Kind          string
	Name          string
	QualifiedName string
	Signature     string
	Doc           string
	StartLine     int
	EndLine       int
	// Entry is set when something outside the code starts this node, such as
	// "main", "route", "job", "event" or "test".
	Entry string

	Repo string // set when reading
	Path string // set when reading
}

// Edge is one place in the code where Source refers to Target. Two calls to the
// same function are two edges.
type Edge struct {
	Source   string // node key
	Relation Relation
	Target   string // node key; it may not be in the graph
	// Seq is the position in which this runs within Source, starting at 1. It is
	// not the position in the text: in a(b()), b runs first.
	Seq       int
	Line      int
	Column    int
	Condition string // the condition it runs under; empty means always
	InLoop    bool
	Timing    Timing
	Certainty Certainty
	Method    string // how the link was found
}

// FileGraph is everything extracted from one file. Every edge must start at one
// of Nodes.
type FileGraph struct {
	File  File
	Nodes []Node
	Edges []Edge
}
