package mg

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// ---------------------------------------------------------------------------
// extractConflictingIndexName
// ---------------------------------------------------------------------------

func TestExtractConflictingIndexName_ExistingIndexPrefix(t *testing.T) {
	// MongoDB sometimes surfaces the conflicting index name after the phrase
	// "existing index: " inside the error message.  The function must extract
	// only the name token, stopping at the first space, comma, or closing brace.
	err := errors.New("index conflict: existing index: myIndex something extra")

	name := extractConflictingIndexName(err)

	assert.Equal(t, "myIndex", name)
}

func TestExtractConflictingIndexName_IndexWithNamePrefix(t *testing.T) {
	// An alternative phrasing used by some MongoDB versions starts with
	// "Index with name: ".  Both prefixes must be handled.
	err := errors.New("Index with name: idx_tenant already exists")

	name := extractConflictingIndexName(err)

	assert.Equal(t, "idx_tenant", name)
}

func TestExtractConflictingIndexName_NoMatchingPrefix_ReturnsEmpty(t *testing.T) {
	// When neither known prefix appears in the message the function must return
	// an empty string so callers can treat it as "name unknown".
	err := errors.New("some completely unrelated error message")

	name := extractConflictingIndexName(err)

	assert.Equal(t, "", name)
}

func TestExtractConflictingIndexName_PrefixPresentButNoTerminator_ReturnsEmpty(t *testing.T) {
	// If the prefix is found but the remainder of the message contains no
	// recognised terminator character (space, comma, or closing brace) the
	// function cannot safely extract a token and must return an empty string.
	// This guards against malformed error strings producing garbage output.
	err := errors.New("existing index: nameWithNoTerminator")

	name := extractConflictingIndexName(err)

	assert.Equal(t, "", name,
		"no terminator after index name must yield an empty result")
}

func TestExtractConflictingIndexName_NameTerminatedByComma(t *testing.T) {
	// Comma is also a valid terminator — validate it is handled correctly.
	err := errors.New("existing index: commaIdx,moreStuff")

	name := extractConflictingIndexName(err)

	assert.Equal(t, "commaIdx", name)
}

func TestExtractConflictingIndexName_NameTerminatedByClosingBrace(t *testing.T) {
	// Closing brace is the third recognised terminator (appears in JSON-style
	// error documents returned by the MongoDB server).
	err := errors.New("existing index: braceIdx}")

	name := extractConflictingIndexName(err)

	assert.Equal(t, "braceIdx", name)
}

func TestExtractConflictingIndexName_FullDefinition(t *testing.T) {
	// MongoDB 7 prints whole definitions, not a name.
	err := errors.New(`An existing index has the same name as the requested index. Requested index: ` +
		`{ v: 2, unique: true, key: { taskID: 1, lane: 1 }, name: "one_live" }, existing index: ` +
		`{ v: 2, unique: true, key: { taskID: 1 }, name: "one_live", partialFilterExpression: { live: true } }`)

	assert.Equal(t, "one_live", extractConflictingIndexName(err))
	assert.Equal(t, "", extractConflictingIndexName(errors.New("existing index: { v: 2 }")))
}

// ---------------------------------------------------------------------------
// isIndexConflict
// ---------------------------------------------------------------------------

func TestIsIndexConflict_CommandErrorCode86_ReturnsTrue(t *testing.T) {
	// MongoDB error code 86 (IndexKeySpecsConflict) is the canonical signal
	// that an index with conflicting key specs already exists.  The function
	// must recognise this code regardless of the message text.
	err := mongo.CommandError{Code: 86, Message: "Index already exists with a different name"}

	assert.True(t, isIndexConflict(err),
		"CommandError with code 86 must be identified as an index conflict")
}

func TestIsIndexConflict_CommandErrorOtherCode_ReturnsFalse(t *testing.T) {
	// Any CommandError that does NOT carry code 86 and does NOT contain the
	// "IndexKeySpecsConflict" string in its message must not be misidentified
	// as an index conflict.
	err := mongo.CommandError{Code: 11000, Message: "duplicate key error"}

	assert.False(t, isIndexConflict(err),
		"CommandError with a non-86 code must not be treated as an index conflict")
}

func TestIsIndexConflict_ErrorContainingIndexKeySpecsConflict_ReturnsTrue(t *testing.T) {
	// Some driver versions or proxy layers wrap the conflict as a plain error
	// whose message contains the string "IndexKeySpecsConflict".  The function
	// must detect this textual signal as well.
	err := errors.New("operation failed: IndexKeySpecsConflict: index already exists")

	assert.True(t, isIndexConflict(err),
		`error message containing "IndexKeySpecsConflict" must be identified as a conflict`)
}

func TestIsIndexConflict_PlainUnrelatedError_ReturnsFalse(t *testing.T) {
	// A completely unrelated error must never be classified as an index
	// conflict — this prevents false positives that would silently swallow
	// legitimate errors during index creation.
	err := errors.New("network timeout")

	assert.False(t, isIndexConflict(err),
		"an unrelated plain error must not be identified as an index conflict")
}
