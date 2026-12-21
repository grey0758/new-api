package taskcommon

import "errors"

// Reference preparation precedes the paid video request. A missing or invalid
// file must not trigger channel failover, a text-only task, or a channel ban.
var ErrReferencePreparation = errors.New("could not prepare video reference; no video submitted")
