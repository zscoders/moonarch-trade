package shield

// Group accounts by their owner and conservative full-balance spending links.
// A common custodian can link distinct people. These groups measure control risk.
type controlLinks map[string]string

func (g controlLinks) root(key string) string {
	root := key
	for g[root] != "" && g[root] != root {
		root = g[root]
	}
	for key != root {
		next := g[key]
		g[key] = root
		key = next
	}
	return root
}
func (g controlLinks) join(owner, delegate string) {
	a, b := g.root(owner), g.root(delegate)
	if a != b {
		g[a] = b
	}
}
