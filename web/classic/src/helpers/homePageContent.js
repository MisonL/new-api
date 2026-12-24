/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

export const HOME_PAGE_CONTENT_STORAGE_KEY = 'home_page_content';

function resolveStorage() {
  if (typeof window === 'undefined') {
    return null;
  }
  try {
    return window.localStorage;
  } catch (_error) {
    return null;
  }
}

export function readCachedHomePageContent(storage = resolveStorage()) {
  if (!storage) {
    return { found: false, content: '' };
  }
  try {
    const content = storage.getItem(HOME_PAGE_CONTENT_STORAGE_KEY);
    if (content === null) {
      return { found: false, content: '' };
    }
    return { found: true, content };
  } catch (_error) {
    return { found: false, content: '' };
  }
}

export function writeCachedHomePageContent(
  content,
  storage = resolveStorage(),
) {
  if (!storage) {
    return;
  }
  try {
    storage.setItem(HOME_PAGE_CONTENT_STORAGE_KEY, content);
  } catch (_error) {
    // Storage may be disabled; the page still renders the fresh content.
  }
}

export function clearCachedHomePageContent(storage = resolveStorage()) {
  if (!storage) {
    return;
  }
  try {
    storage.removeItem(HOME_PAGE_CONTENT_STORAGE_KEY);
  } catch (_error) {
    // Storage may be disabled.
  }
}

/**
 * Decides what the home page body should paint.
 *
 * 'pending' is the first-visit window: the request has not answered and
 * nothing is cached. Painting the custom branch then renders an empty
 * container, which reads as a blank page until the round trip finishes.
 */
export function resolveHomeRenderMode({ loaded, content }) {
  if (content) {
    return 'custom';
  }
  if (!loaded) {
    return 'pending';
  }
  return 'builtin';
}

/**
 * Maps a /api/home_page_content response to the value to persist, or null
 * when storage must stay untouched. A successful but empty answer is stored
 * as the empty string so a site without custom home content is recognised on
 * the next visit instead of clearing the key and blocking every first paint.
 */
export function resolveHomePageContentCacheWrite(success, data) {
  if (!success) {
    return null;
  }
  return typeof data === 'string' ? data : '';
}
