package dispatch

import (
	"context"
	"strings"
)

// A repo can rename its default branch (master to main). A checkout made
// before still names the old one, in its remote's saved HEAD and as its
// local branch, and git updates neither: fetching the old name fails, and
// a plain fetch keeps the old remote-tracking ref, so the checkout looks
// up to date forever. Upkeep follows a rename after each fetch; a
// dispatch does when the branch it fetches is gone.

// followRenameFn follows a rename of remote $r's default branch, after a
// fetch of $r: it saves the remote's current default as $r's HEAD, sets
// $def to it, and renames the local branch of the old default to match,
// setting $renamed to the old name. It renames only when there is no
// local $def and the old branch is gone from the remote, and with $dry
// set to 1 only says so in $renamed. A rename moves no commit or file, so
// uncommitted work and unpushed commits stay as they are.
const followRenameFn = `old=$(git symbolic-ref -q --short "refs/remotes/$r/HEAD" 2>/dev/null); old=${old#"$r"/}
git remote set-head "$r" -a >/dev/null 2>&1
` + defaultBranchFn + `
renamed=
if [ -n "$def" ] && ! git rev-parse -q --verify "refs/heads/$def" >/dev/null; then
  for c in "$old" main master; do
    if [ -z "$c" ] || [ "$c" = "$def" ]; then continue; fi
    git rev-parse -q --verify "refs/heads/$c" >/dev/null || continue
    git ls-remote --exit-code --heads "$r" "refs/heads/$c" >/dev/null 2>&1
    [ $? -eq 2 ] || continue # 2: the remote answered, without it
    if [ "$dry" != 1 ]; then
      git branch -m "$c" "$def" 2>/dev/null || continue
      git branch -q -u "$r/$def" "$def" >/dev/null 2>&1
    fi
    renamed=$c
    break
  done
fi`

// remoteRefGone reports whether err is git's refusal to fetch a branch
// the remote doesn't have.
func remoteRefGone(err error) bool {
	return err != nil && strings.Contains(err.Error(), "couldn't find remote ref")
}

// followRename follows a rename of upstream's default branch in the
// checkout dir on m, and returns the branch's name now.
func followRename(ctx context.Context, m Machine, dir string) (string, error) {
	out, err := m.shell(ctx, "cd -- "+shellQuoteTilde(dir)+" || exit 1\n"+
		"r=upstream\ndry=0\n"+
		"git fetch -q \"$r\" || exit 1\n"+
		followRenameFn+"\n"+
		"printf 'DEF %s\\n' \"$def\"\n")
	if err != nil {
		return "", err
	}
	for _, line := range nonEmptyLines(out) {
		if def, ok := strings.CutPrefix(line, "DEF "); ok {
			return strings.TrimSpace(def), nil
		}
	}
	return "", nil
}
