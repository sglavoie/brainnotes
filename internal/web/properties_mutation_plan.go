package web

import (
	"github.com/sglavoie/brainnotes/internal/propworkbench"
)

// Journal command labels. History and undo read these, so they name the user's
// action rather than the internal endpoint.
const (
	propertySetCommand          = "bn serve property set"
	propertyUnsetCommand        = "bn serve property unset"
	propertyReplaceCommand      = "bn serve property replace value"
	propertyRenameCommand       = "bn serve property rename"
	propertyRepairCommand       = "bn serve property repair"
	propertyListAddCommand      = "bn serve property list add"
	propertySchemaUpsertCommand = "bn serve property schema upsert"
	propertySchemaDeleteCommand = "bn serve property schema delete"
)

type propertyPlan = propworkbench.Plan
type propertyPlanNote = propworkbench.NoteChange
type propertyConfigPlan = propworkbench.ConfigChange
type propertySchemaPlan = propworkbench.SchemaPlan
type propertyBlocker = propworkbench.Blocker
type propertyViolationProjection = propworkbench.Projection

const (
	propertyBlockerParseError     = propworkbench.BlockerParseError
	propertyBlockerNotFound       = propworkbench.BlockerNotFound
	propertyBlockerKeyConflict    = propworkbench.BlockerKeyConflict
	propertyBlockerConfigConflict = propworkbench.BlockerConfigConflict
	propertyBlockerRepairSkip     = propworkbench.BlockerRepairSkip
)
