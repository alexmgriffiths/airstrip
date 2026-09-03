import type { MouseEvent } from 'react'
import { Chip } from '../Chip/Chip'
import './GitHubLink.css'

const GITHUB = 'https://github.com'

/** Links open in a new tab and never bubble to a clickable row or card around them. */
function stop(e: MouseEvent) {
  e.stopPropagation()
}

/** A short SHA linking to the commit on GitHub, so the diff is one click away. */
export function CommitLink({ repo, sha, length = 7 }: { repo: string; sha: string; length?: number }) {
  if (!sha) return null
  const short = sha.slice(0, length)
  if (!repo) return <span className="mono">{short}</span>
  return (
    <a className="ghlink mono" href={`${GITHUB}/${repo}/commit/${sha}`} target="_blank" rel="noreferrer" onClick={stop} title={`View commit ${short} on GitHub`}>
      {short}
    </a>
  )
}

/** The repository's full name, linking to it. */
export function RepoLink({ repo }: { repo: string }) {
  if (!repo) return null
  return (
    <a className="ghlink mono" href={`${GITHUB}/${repo}`} target="_blank" rel="noreferrer" onClick={stop} title="Open the repository on GitHub">
      {repo}
    </a>
  )
}

/** The branch as a chip, linking to its tree on GitHub. */
export function BranchLink({ repo, branch }: { repo: string; branch: string }) {
  if (!branch) return null
  if (!repo) return <Chip mono>{branch}</Chip>
  return (
    <a className="ghlink ghlink--chip" href={`${GITHUB}/${repo}/tree/${encodeURIComponent(branch)}`} target="_blank" rel="noreferrer" onClick={stop} title={`Open ${branch} on GitHub`}>
      <Chip mono>{branch}</Chip>
    </a>
  )
}
