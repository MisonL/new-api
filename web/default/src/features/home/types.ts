// ============================================================================
// Home Page Types
// ============================================================================

import type { HomeRenderMode } from './lib/home-page-content-cache'

/**
 * Response from home page content API
 */
export interface HomePageContentResponse {
  success: boolean
  message?: string
  data?: string
}

export interface HomePageContentCache {
  found: boolean
  content: string
}

/**
 * Home page content result from hook
 */
export interface HomePageContentResult {
  content: string
  isLoaded: boolean
  isUrl: boolean
  renderMode: HomeRenderMode
}
