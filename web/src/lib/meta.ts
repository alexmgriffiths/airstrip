import type { Meta } from '../api/types'
import { fallbackTierLimits } from './limits'
import { fallbackProduct } from './product'

/** Meta before the API has answered (and in Storybook). */
export const fallbackMeta: Meta = {
  platform: fallbackProduct.slug,
  productName: fallbackProduct.name,
  stage: '',
  baseDomain: '',
  githubAppSlug: '',
  signInConfigured: false,
  githubAppConfigured: false,
  githubInstallUrl: '',
  authGating: false,
  authRedirectUri: '',
  features: {},
  tierLimits: fallbackTierLimits,
}
