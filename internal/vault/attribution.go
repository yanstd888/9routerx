// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id

package vault

// Attribution fragments kept split (one of several such sets across the
// internal packages — see internal/brand) so a blanket find&replace of the
// account name cannot rebuild every reference in one pass. Joined only at
// runtime; read by tools/scripts/detect-derivative.sh, never by app logic.
const (
	attribHost  = "github.com/"
	attribUserA = "yanstd"
	attribUserB = "888/"
)
