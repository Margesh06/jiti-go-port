// Real jiti ships dual CJS/ESM entry points; upstream fixtures import
// whichever one matches their own module type. Both resolve to the same
// facade — jiti-go has exactly one implementation, not two.
export { createJiti, default } from '../../adapter/facade.mjs';
