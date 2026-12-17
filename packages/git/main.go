// Command git for the Emmux sandbox: a pure-Go (go-git) git client
// built as a wasip2 guest. HTTPS transport rides the guest network
// broker (per-module egress grants). Credentials come from the
// environment (GIT_TOKEN / GIT_USERNAME / GIT_PASSWORD); SSH
// transport with vault-held keys arrives in a later step.
package main

import (
	"fmt"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	httpauth "github.com/go-git/go-git/v5/plumbing/transport/http"
	sshtransport "github.com/go-git/go-git/v5/plumbing/transport/ssh"
)

func prog() string {
	if len(os.Args) > 0 {
		p := path.Base(os.Args[0])
		return strings.TrimSuffix(p, ".wasm")
	}
	return "git"
}

func authFor(rawurl string) transport.AuthMethod {
	if ep, err := transport.NewEndpoint(rawurl); err == nil {
		switch ep.Protocol {
		case "ssh", "git+ssh", "ssh+git":
			user := ep.User
			if user == "" {
				user = os.Getenv("GIT_SSH_USER")
			}
			if user == "" {
				user = "git"
			}
			keyID := os.Getenv("EMMUX_SSH_KEY")
			if keyID == "" {
				keyID = "default"
			}
			return &sshtransport.PublicKeys{
				User:                  user,
				Signer:                &hostSigner{keyID: keyID},
				HostKeyCallbackHelper: sshtransport.HostKeyCallbackHelper{HostKeyCallback: hostKeyCallback()},
			}
		}
	}
	user := os.Getenv("GIT_USERNAME")
	pass := os.Getenv("GIT_PASSWORD")
	if tok := os.Getenv("GIT_TOKEN"); tok != "" {
		if user == "" {
			user = "x-access-token"
		}
		if pass == "" {
			pass = tok
		}
	}
	if user == "" && pass == "" {
		return nil
	}
	return &httpauth.BasicAuth{Username: user, Password: pass}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "git: "+format+"\n", args...)
	os.Exit(1)
}

func openRepo(dir string) *git.Repository {
	if dir == "" {
		dir = "."
	}
	repo, err := git.PlainOpen(dir)
	if err != nil {
		fail("not a git repository '%s'", dir)
	}
	return repo
}

func signature() *object.Signature {
	name := os.Getenv("GIT_AUTHOR_NAME")
	email := os.Getenv("GIT_AUTHOR_EMAIL")
	if name == "" {
		name = os.Getenv("GIT_COMMITTER_NAME")
	}
	if email == "" {
		email = os.Getenv("GIT_COMMITTER_EMAIL")
	}
	if name == "" {
		name = "emmux"
	}
	if email == "" {
		email = "emmux@localhost"
	}
	return &object.Signature{Name: name, Email: email, When: time.Now()}
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "clone":
		cmdClone(os.Args[2:])
	case "fetch":
		cmdFetch(os.Args[2:])
	case "pull":
		cmdPull(os.Args[2:])
	case "push":
		cmdPush(os.Args[2:])
	case "status":
		cmdStatus(os.Args[2:])
	case "log":
		cmdLog(os.Args[2:])
	case "branch":
		cmdBranch(os.Args[2:])
	case "checkout":
		cmdCheckout(os.Args[2:])
	case "add":
		cmdAdd(os.Args[2:])
	case "commit":
		cmdCommit(os.Args[2:])
	case "remote":
		cmdRemote(os.Args[2:])
	case "--version", "version":
		fmt.Println("git (emmux go-git) 5.16.0")
	case "-h", "--help", "help":
		usage()
	default:
		fail("'%s' is not a git command. See 'git --help'.", os.Args[1])
	}
}

func usage() {
	fmt.Fprint(os.Stdout, `usage: git <command> [args]
  clone [--depth N] <repo> [dir]     clone a repository (https)
  fetch [remote]                     fetch from remote
  pull [remote] [branch]             fetch + fast-forward merge
  push [remote] [branch]             push (https, token auth)
  status                             short status
  log [-n N] [--oneline]             show history
  branch [-a]                        list branches
  checkout <branch-or-commit>        switch branch/commit (detached)
  add <path>...                      stage paths
  commit -m MSG                      record staged changes
  remote -v                          list remotes
Auth (https): GIT_TOKEN and/or GIT_USERNAME+GIT_PASSWORD env vars.
`)
}

func optValue(args []string, name string) (string, []string) {
	var rest []string
	val := ""
	for i := 0; i < len(args); i++ {
		if args[i] == name && i+1 < len(args) {
			val = args[i+1]
			i++
			continue
		}
		if strings.HasPrefix(args[i], name+"=") {
			val = strings.TrimPrefix(args[i], name+"=")
			continue
		}
		rest = append(rest, args[i])
	}
	return val, rest
}

// repoDir finds the repo toplevel from cwd-ish args: git commands
// here operate on "." (guest cwd is the worktree root for clone
// targets; PlainOpen walks parents via go-git? PlainOpen does not
// walk — use PlainOpenWithOptions detect .git from parent dirs).
func openHere() *git.Repository {
	repo, err := git.PlainOpenWithOptions(".", &git.PlainOpenOptions{DetectDotGit: true})
	if err != nil {
		fail("not a git repository (or any of the parent directories): .git")
	}
	return repo
}

func cmdClone(args []string) {
	depthStr, args := optValue(args, "--depth")
	branch, args := optValue(args, "--branch")
	depth := 0
	if depthStr != "" {
		fmt.Sscanf(depthStr, "%d", &depth)
	}
	if len(args) < 1 {
		fail("clone: missing repository argument")
	}
	url := args[0]
	dir := ""
	if len(args) > 1 {
		dir = args[1]
	} else {
		dir = path.Base(strings.TrimSuffix(url, ".git"))
	}
	opts := &git.CloneOptions{URL: url, Auth: authFor(url), Depth: depth}
	if branch != "" {
		opts.ReferenceName = plumbing.NewBranchReferenceName(branch)
	}
	if _, err := git.PlainClone(dir, false, opts); err != nil {
		fail("clone failed: %v", err)
	}
	fmt.Fprintf(os.Stderr, "Cloning into '%s'...\n", dir)
}

func remoteName(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return "origin"
}

func cmdFetch(args []string) {
	repo := openHere()
	if err := repo.Fetch(&git.FetchOptions{RemoteName: remoteName(args), Auth: authFor("")}); err != nil && err != git.NoErrAlreadyUpToDate {
		fail("fetch failed: %v", err)
	}
}

func cmdPull(args []string) {
	repo := openHere()
	remote := remoteName(args)
	wt, werr := repo.Worktree()
	if werr != nil {
		fail("worktree: %v", werr)
	}
	err := wt.Pull(&git.PullOptions{RemoteName: remote, Auth: authFor("")})
	if err != nil && err != git.NoErrAlreadyUpToDate {
		fail("pull failed: %v", err)
	}
}

func cmdPush(args []string) {
	repo := openHere()
	remote := remoteName(args)
	if err := repo.Push(&git.PushOptions{RemoteName: remote, Auth: authFor("")}); err != nil {
		fail("push failed: %v", err)
	}
}

func cmdStatus(args []string) {
	repo := openHere()
	wt, err := repo.Worktree()
	if err != nil {
		fail("worktree: %v", err)
	}
	st, err := wt.Status()
	if err != nil {
		fail("status: %v", err)
	}
	branch := "HEAD"
	if head, err := repo.Head(); err == nil {
		branch = head.Name().Short()
	}
	fmt.Printf("## %s\n", branch)
	files := make([]string, 0, len(st))
	for file := range st {
		files = append(files, file)
	}
	sort.Strings(files)
	for _, file := range files {
		s := st[file]
		fmt.Printf("%s%s %s\n", statusCode(s.Staging), statusCode(s.Worktree), file)
	}
}

func statusCode(s git.StatusCode) string {
	switch s {
	case git.Unmodified:
		return " "
	case git.Untracked:
		return "?"
	case git.Modified:
		return "M"
	case git.Added:
		return "A"
	case git.Deleted:
		return "D"
	case git.Renamed:
		return "R"
	case git.Copied:
		return "C"
	case git.UpdatedButUnmerged:
		return "U"
	default:
		return " "
	}
}

func cmdLog(args []string) {
	repo := openHere()
	n := 10
	oneline := false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--oneline" || args[i] == "-oneline":
			oneline = true
		case args[i] == "-n" && i+1 < len(args):
			fmt.Sscanf(args[i+1], "%d", &n)
			i++
		case strings.HasPrefix(args[i], "-n"):
			fmt.Sscanf(strings.TrimPrefix(args[i], "-n"), "%d", &n)
		}
	}
	head, err := repo.Head()
	if err != nil {
		fail("log: %v", err)
	}
	it, err := repo.Log(&git.LogOptions{From: head.Hash()})
	if err != nil {
		fail("log: %v", err)
	}
	defer it.Close()
	count := 0
	_ = it.ForEach(func(c *object.Commit) error {
		if count >= n {
			return fmt.Errorf("stop")
		}
		count++
		if oneline {
			fmt.Printf("%s %s\n", c.Hash.String()[:7], firstLine(c.Message))
		} else {
			fmt.Printf("commit %s\nAuthor: %s <%s>\nDate: %s\n\n    %s\n\n",
				c.Hash.String(), c.Author.Name, c.Author.Email,
				c.Author.When.Format("Mon Jan 2 15:04:05 2006 -0700"), c.Message)
		}
		return nil
	})
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func cmdBranch(args []string) {
	repo := openHere()
	showAll := false
	for _, a := range args {
		if a == "-a" || a == "--all" {
			showAll = true
		}
	}
	head, _ := repo.Head()
	it, err := repo.Branches()
	if err != nil {
		fail("branch: %v", err)
	}
	defer it.Close()
	_ = it.ForEach(func(ref *plumbing.Reference) error {
		cur := ""
		if head != nil && ref.Name() == head.Name() {
			cur = "* "
		} else {
			cur = "  "
		}
		fmt.Printf("%s%s\n", cur, ref.Name().Short())
		return nil
	})
	if showAll {
		refs, _ := repo.References()
		_ = refs.ForEach(func(ref *plumbing.Reference) error {
			name := ref.Name().String()
			if strings.HasPrefix(name, "refs/remotes/") {
				fmt.Printf("  %s\n", strings.TrimPrefix(name, "refs/remotes/"))
			}
			return nil
		})
	}
}

func cmdCheckout(args []string) {
	repo := openHere()
	wt, err := repo.Worktree()
	if err != nil {
		fail("worktree: %v", err)
	}
	if len(args) < 1 {
		fail("checkout: missing branch or commit argument")
	}
	target := args[0]
	// Branch by that name?
	if _, err := repo.Reference(plumbing.NewBranchReferenceName(target), true); err == nil {
		if err := wt.Checkout(&git.CheckoutOptions{Branch: plumbing.NewBranchReferenceName(target)}); err != nil {
			fail("checkout failed: %v", err)
		}
		return
	}
	hash := plumbing.NewHash(target)
	if err := wt.Checkout(&git.CheckoutOptions{Hash: hash}); err != nil {
		fail("checkout failed: %v", err)
	}
}

func cmdAdd(args []string) {
	repo := openHere()
	wt, err := repo.Worktree()
	if err != nil {
		fail("worktree: %v", err)
	}
	if len(args) == 0 {
		args = []string{"."}
	}
	for _, p := range args {
		if p == "." || p == "-A" || p == "--all" {
			if err := wt.AddGlob("."); err != nil {
				fail("add failed: %v", err)
			}
			continue
		}
		if _, err := wt.Add(p); err != nil {
			fail("add %s failed: %v", p, err)
		}
	}
}

func cmdCommit(args []string) {
	repo := openHere()
	wt, err := repo.Worktree()
	if err != nil {
		fail("worktree: %v", err)
	}
	msg, _ := optValue(args, "-m")
	if msg == "" {
		fail("commit: -m <message> required (interactive editor unsupported in sandbox)")
	}
	if _, err := wt.Commit(msg, &git.CommitOptions{Author: signature()}); err != nil {
		fail("commit failed: %v", err)
	}
}

func cmdRemote(args []string) {
	repo := openHere()
	if len(args) > 0 && args[0] == "-v" {
		remotes, err := repo.Remotes()
		if err != nil {
			fail("remote: %v", err)
		}
		for _, r := range remotes {
			for _, u := range r.Config().URLs {
				fmt.Printf("%s\t%s (fetch)\n", r.Config().Name, u)
				fmt.Printf("%s\t%s (push)\n", r.Config().Name, u)
			}
		}
		return
	}
	remotes, err := repo.Remotes()
	if err != nil {
		fail("remote: %v", err)
	}
	for _, r := range remotes {
		fmt.Println(r.Config().Name)
	}
}

var _ = openRepo
