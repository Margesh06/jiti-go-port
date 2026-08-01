// Real jiti ships dual CJS/ESM entry points; upstream fixtures import
// whichever one matches their own module type. Node's own require() can
// load an ES module synchronously as of Node 20.19+/22.12+ (no top-level
// await in the target — facade.mjs has none), which is what makes a
// genuine (not faked) CJS bridge to the single ESM facade possible at all;
// older Node has no synchronous ESM evaluation API, period, so this
// bridge's floor is that Node version.
//
// module.exports = require(esmTarget) alone isn't enough: some fixtures
// reach this file through a *static* `import { createJiti } from
// "./jiti.cjs"`, and Node resolves that against cjs-module-lexer's
// syntactic scan of this file's own source, not against what require()
// returns at runtime — it can't see through a require() of an ESM target
// to discover that target's named exports. Assigning each name via its
// own literal `module.exports.x = ...` statement is what makes the lexer
// find it.
const facade = require('../../adapter/facade.mjs');
module.exports = facade.createJiti;
module.exports.createJiti = facade.createJiti;
module.exports.default = facade.default;
module.exports.stampOf = facade.stampOf;
