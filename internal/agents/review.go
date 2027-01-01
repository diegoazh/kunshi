package agents

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// Choice is the user's answer to a Question.
type Choice int

// The choices. ChoiceTheirs takes gentle-ai's version where the two cannot be
// put together.
const (
	ChoiceLater Choice = iota
	ChoiceNo
	ChoiceYes
	ChoiceTheirs
)

// Versions are the two texts the user picks from when kunshi cannot merge.
type Versions struct {
	Why          string
	Mine, Theirs []string
}

// Question is one thing `review` asks. Its texts are what the user reads.
type Question struct {
	Kind, Subject string
	// Text is one plain sentence; Diff is marked with "- ", "+ " and "  ".
	Text string
	Diff []string
	// Yes and No are the option labels; "" means the option is not offered.
	Yes, No string
	// Removes says Yes takes text out of the user's files, so it is never the
	// option already chosen.
	Removes bool
	// Both is set when answering yes needs the user to pick a version.
	Both *Versions
	// Group joins the same question of several profiles that share a file.
	Group string
	// State fingerprints what the answer was given about.
	State string
}

// Reviewer is implemented by rules that have questions of their own.
type Reviewer interface {
	// Questions lists what is pending now (read-only).
	Questions(RuleCtx) ([]Question, error)
	// Answer stages the answer: it changes the content of the user's files in
	// staged (path to new content, read before the file on disk) and returns
	// the edit of the profile's post_rules node, nil for none.
	Answer(rc RuleCtx, q Question, c Choice, staged map[string][]byte) (func(postRules *yaml.Node) error, error)
}

// InputError is a file of the user that cannot be used; review changes
// nothing while there is one.
type InputError struct{ File, Problem string }

func (e *InputError) Error() string { return fmt.Sprintf("%s: %s", e.File, e.Problem) }

// Sharer is a Reviewer whose answers can rewrite a file other profiles use too.
type Sharer interface {
	// SharedFile is that file; "" when the profile has none.
	SharedFile() string
	// Receives reports whether gentle-ai still sends this profile the part.
	Receives(rc RuleCtx, part string) (bool, error)
}
