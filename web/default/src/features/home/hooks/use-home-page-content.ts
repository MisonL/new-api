import { useEffect, useState } from 'react'
import i18next from 'i18next'
import { toast } from 'sonner'
import { getHomePageContent } from '../api'
import {
  clearCachedHomePageContent,
  readCachedHomePageContent,
  writeCachedHomePageContent,
} from '../lib/home-page-content-cache'
import type { HomePageContentResult } from '../types'

/**
 * Hook to load and manage custom home page content
 * Supports both Markdown/HTML content and iframe URLs
 *
 * Cached content is rendered on the first paint; the API refresh happens in
 * the background so a slow or unavailable endpoint never blocks the landing
 * page once a previous response is cached.
 */
export function useHomePageContent(): HomePageContentResult {
  const [cached] = useState(readCachedHomePageContent)
  const [content, setContent] = useState(cached.content)
  const [isLoaded, setIsLoaded] = useState(cached.found)

  useEffect(() => {
    let mounted = true

    const loadContent = async () => {
      try {
        const response = await getHomePageContent()
        const { success, data } = response

        if (!mounted) return

        if (success && data) {
          setContent(data)
          writeCachedHomePageContent(data)
        } else {
          // Clear content if API returns empty
          setContent('')
          clearCachedHomePageContent()
        }
        setIsLoaded(true)
      } catch (error) {
        if (!mounted) return
        // eslint-disable-next-line no-console
        console.error('Failed to load home page content:', error)
        // Keep a valid cached page instead of replacing it with an error.
        if (!cached.found) {
          toast.error(i18next.t('Failed to load home page content'))
        }
        setIsLoaded(true)
      }
    }

    loadContent()

    return () => {
      mounted = false
    }
  }, [cached.found])

  let isUrl = false
  try {
    const url = new URL(content)
    isUrl = url.protocol === 'http:' || url.protocol === 'https:'
  } catch {
    // not a URL
  }

  return { content, isLoaded, isUrl }
}
