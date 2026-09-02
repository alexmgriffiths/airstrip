/** Server rule from API.md: ^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$ */
export const NAME_RE = /^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$/

export function slugify(input: string): string {
  return input
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 40)
    .replace(/-+$/g, '')
}

export function nameProblem(name: string): string | null {
  if (name.length < 3) return 'Use at least 3 characters.'
  if (name.length > 40) return 'Use at most 40 characters.'
  if (!NAME_RE.test(name)) return 'Lowercase letters, numbers and hyphens only; must start and end with a letter or number.'
  return null
}

export function shortSha(sha: string): string {
  return sha ? sha.slice(0, 7) : ''
}
