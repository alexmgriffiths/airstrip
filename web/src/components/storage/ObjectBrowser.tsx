import { Fragment, useRef, useState, type DragEvent } from 'react'
import type { StorageObject } from '../../api/types'
import { baseName, bytes } from '../../lib/format'
import { dateTime, relativeTime } from '../../lib/time'
import { ConfirmButton } from '../../ui/Actions/ConfirmButton'
import { CopyButton } from '../../ui/Actions/CopyButton'
import { Button } from '../../ui/Button/Button'
import { Chip } from '../../ui/Chip/Chip'
import { EmptyState, ErrorNote, Loading } from '../../ui/Feedback/Feedback'
import { Input } from '../../ui/Form/Input'
import { SkeletonTable } from '../../ui/Skeleton/Skeleton'
import './ObjectBrowser.css'

export type Upload = { id: string; key: string; size: number; progress: number; status: 'uploading' | 'done' | 'error'; error?: string }

export type ObjectBrowserProps = {
  bucket: string
  prefix: string
  prefixes: string[]
  objects: StorageObject[]
  loading?: boolean
  error?: string | null
  nextToken?: string
  onNavigate: (prefix: string) => void
  onMore?: () => void
  onRefresh?: () => void

  selectedKey: string | null
  onSelect: (key: string | null) => void
  detail?: StorageObject | null
  detailLoading?: boolean
  /** A URL for an inline preview of the selected image, when there is one. */
  previewUrl?: string | null

  checked: ReadonlySet<string>
  onCheck: (key: string, on: boolean) => void
  onCheckAll: (on: boolean) => void

  uploads: Upload[]
  onUploadFiles: (files: File[]) => void
  onDismissUpload?: (id: string) => void
  onDownload: (key: string) => void
  onDelete: (keys: string[]) => Promise<void>
  onCreateFolder: (name: string) => Promise<void>
  retentionDays?: number
}

/**
 * The bucket browser. Prefixes act as folders; the whole list is a drop
 * zone; uploads appear in the list with a progress bar; checkboxes feed a
 * bulk toolbar and each row has hover actions; the selected object opens a
 * details panel on the right.
 */
export function ObjectBrowser(p: ObjectBrowserProps) {
  const [dragging, setDragging] = useState(0)
  const [folderOpen, setFolderOpen] = useState(false)
  const [folderName, setFolderName] = useState('')
  const [creating, setCreating] = useState(false)
  const fileInput = useRef<HTMLInputElement>(null)

  const crumbs = p.prefix.split('/').filter(Boolean)
  const visible = p.objects.filter((o) => !o.key.endsWith('/'))
  const allChecked = visible.length > 0 && visible.every((o) => p.checked.has(o.key))
  const someChecked = p.checked.size > 0

  function onDrop(e: DragEvent) {
    e.preventDefault()
    setDragging(0)
    const files = Array.from(e.dataTransfer.files ?? [])
    if (files.length) p.onUploadFiles(files)
  }

  async function createFolder() {
    const name = folderName.trim().replace(/^\/+|\/+$/g, '')
    if (!name) return
    setCreating(true)
    try {
      await p.onCreateFolder(name)
      setFolderName('')
      setFolderOpen(false)
    } finally {
      setCreating(false)
    }
  }

  return (
    <div className="ob">
      <div className="ob__toolbar">
        <nav className="ob__crumbs" aria-label="Folder">
          <button type="button" className="ob__crumb ob__crumb--root" onClick={() => p.onNavigate('')}>
            {p.bucket}
          </button>
          {crumbs.map((c, i) => {
            const to = crumbs.slice(0, i + 1).join('/') + '/'
            const last = i === crumbs.length - 1
            return (
              <Fragment key={to}>
                <span className="ob__sep" aria-hidden="true">
                  /
                </span>
                {last ? (
                  <span className="ob__crumb is-current" aria-current="location">
                    {c}
                  </span>
                ) : (
                  <button type="button" className="ob__crumb" onClick={() => p.onNavigate(to)}>
                    {c}
                  </button>
                )}
              </Fragment>
            )
          })}
        </nav>
        <div className="ob__actions">
          {someChecked ? (
            <>
              <span className="small strong">{p.checked.size} selected</span>
              <Button size="sm" variant="ghost" onClick={() => p.onCheckAll(false)}>
                Clear
              </Button>
              {p.checked.size === 1 && (
                <Button size="sm" onClick={() => p.onDownload([...p.checked][0])}>
                  Download
                </Button>
              )}
              <ConfirmButton
                label={`Delete ${p.checked.size}…`}
                variant="danger"
                question={`Delete ${p.checked.size} ${p.checked.size === 1 ? 'object' : 'objects'} permanently?`}
                onConfirm={() => p.onDelete([...p.checked])}
              />
            </>
          ) : (
            <>
              {p.onRefresh && (
                <Button size="sm" variant="ghost" onClick={p.onRefresh}>
                  Refresh
                </Button>
              )}
              <Button size="sm" onClick={() => setFolderOpen((v) => !v)}>
                Create folder
              </Button>
              <Button size="sm" variant="primary" onClick={() => fileInput.current?.click()}>
                Upload
              </Button>
              <input
                ref={fileInput}
                type="file"
                multiple
                hidden
                onChange={(e) => {
                  const files = Array.from(e.target.files ?? [])
                  if (files.length) p.onUploadFiles(files)
                  e.target.value = ''
                }}
              />
            </>
          )}
        </div>
      </div>

      {folderOpen && (
        <form
          className="ob__folder"
          onSubmit={(e) => {
            e.preventDefault()
            void createFolder()
          }}
        >
          <span className="small muted mono">{p.prefix || ''}</span>
          <Input mono value={folderName} onChange={(e) => setFolderName(e.target.value)} placeholder="folder-name" autoFocus style={{ maxWidth: 260 }} aria-label="Folder name" />
          <Button size="sm" variant="primary" type="submit" loading={creating} disabled={!folderName.trim()}>
            Create
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setFolderOpen(false)}>
            Cancel
          </Button>
        </form>
      )}

      <div className={`ob__body${p.detail !== undefined && p.selectedKey ? ' has-panel' : ''}`}>
        <div
          className={`ob__list${dragging > 0 ? ' is-dragging' : ''}`}
          onDragEnter={(e) => {
            e.preventDefault()
            setDragging((d) => d + 1)
          }}
          onDragLeave={() => setDragging((d) => Math.max(0, d - 1))}
          onDragOver={(e) => e.preventDefault()}
          onDrop={onDrop}
        >
          {p.error && <ErrorNote>{p.error}</ErrorNote>}
          {p.loading && p.objects.length === 0 && p.prefixes.length === 0 && !p.error && <SkeletonTable rows={5} cols={3} />}
          {!p.loading && !p.error && p.objects.length === 0 && p.prefixes.length === 0 && p.uploads.length === 0 && (
            <EmptyState compact title={p.prefix ? 'This folder is empty' : 'Nothing stored yet'} body="Drop files here or press Upload. The app writes here too, through S3_BUCKET." />
          )}
          {(p.prefixes.length > 0 || visible.length > 0 || p.uploads.length > 0) && (
            <table className={`ob__table${p.loading ? ' is-stale' : ''}`}>
              <thead>
                <tr>
                  <th className="ob__check">
                    <input type="checkbox" aria-label="Select all" checked={allChecked} onChange={(e) => p.onCheckAll(e.target.checked)} disabled={visible.length === 0} />
                  </th>
                  <th>Name</th>
                  <th>Last modified</th>
                  <th className="is-right">Size</th>
                  <th className="ob__acts-head" aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {p.uploads.map((u) => (
                  <tr key={u.id} className="ob__row ob__row--upload">
                    <td className="ob__check" />
                    <td>
                      <span className="ob__ico ob__ico--file" aria-hidden="true" />
                      <span className="ob__name">{baseName(u.key)}</span>
                    </td>
                    <td colSpan={2}>
                      {u.status === 'error' ? (
                        <span className="small" style={{ color: 'var(--bad)' }}>
                          {u.error ?? 'Upload failed'}
                        </span>
                      ) : u.status === 'done' ? (
                        <Chip tone="ok">uploaded</Chip>
                      ) : (
                        <span className="ob__prog" aria-label={`${u.progress}%`}>
                          <span style={{ width: `${u.progress}%` }} />
                        </span>
                      )}
                    </td>
                    <td className="is-right small dim">
                      {u.status === 'uploading' ? `${u.progress}%` : bytes(u.size)}
                      {u.status !== 'uploading' && p.onDismissUpload && (
                        <Button size="sm" variant="ghost" onClick={() => p.onDismissUpload?.(u.id)} aria-label="Dismiss">
                          ×
                        </Button>
                      )}
                    </td>
                  </tr>
                ))}
                {p.prefixes.map((pre) => (
                  <tr key={pre} className="ob__row ob__row--folder" onClick={() => p.onNavigate(pre)}>
                    <td className="ob__check" onClick={(e) => e.stopPropagation()}>
                      <input type="checkbox" aria-label={`Select ${baseName(pre)}`} checked={p.checked.has(pre)} onChange={(e) => p.onCheck(pre, e.target.checked)} />
                    </td>
                    <td>
                      <span className="ob__ico ob__ico--folder" aria-hidden="true" />
                      <span className="ob__name">{baseName(pre)}/</span>
                    </td>
                    <td className="dim">—</td>
                    <td className="is-right dim">—</td>
                    <td className="ob__acts">
                      <span className="ob__hover" onClick={(e) => e.stopPropagation()}>
                        <CopyButton text={pre} label="Copy key" />
                        <ConfirmButton label="Delete" variant="ghost" question={`Delete ${baseName(pre)}/ and everything in it?`} onConfirm={() => p.onDelete([pre])} />
                      </span>
                    </td>
                  </tr>
                ))}
                {visible.map((o) => {
                  const selected = p.selectedKey === o.key
                  return (
                    <tr key={o.key} className={`ob__row${selected ? ' is-selected' : ''}`} onClick={() => p.onSelect(selected ? null : o.key)}>
                      <td className="ob__check" onClick={(e) => e.stopPropagation()}>
                        <input type="checkbox" aria-label={`Select ${baseName(o.key)}`} checked={p.checked.has(o.key)} onChange={(e) => p.onCheck(o.key, e.target.checked)} />
                      </td>
                      <td>
                        <span className="ob__ico ob__ico--file" aria-hidden="true" />
                        <span className="ob__name">{baseName(o.key)}</span>
                      </td>
                      <td className="dim" title={dateTime(o.lastModified)}>
                        {relativeTime(o.lastModified)}
                      </td>
                      <td className="is-right">{bytes(o.size)}</td>
                      <td className="ob__acts">
                        <span className="ob__hover" onClick={(e) => e.stopPropagation()}>
                          <Button size="sm" variant="ghost" onClick={() => p.onDownload(o.key)}>
                            Download
                          </Button>
                          <CopyButton text={o.key} label="Copy key" />
                          <ConfirmButton label="Delete" variant="ghost" question={`Delete ${baseName(o.key)}?`} onConfirm={() => p.onDelete([o.key])} />
                        </span>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          )}
          {p.nextToken && p.onMore && (
            <div className="ob__more">
              <Button size="sm" onClick={p.onMore} loading={p.loading}>
                Show more
              </Button>
            </div>
          )}
          {dragging > 0 && (
            <div className="ob__drop" aria-hidden="true">
              Drop to upload to {p.prefix ? p.prefix : 'the bucket root'}
            </div>
          )}
        </div>

        {p.selectedKey && p.detail !== undefined && (
          <aside className="ob__panel" aria-label="Object details">
            <div className="ob__panel-head">
              <span className="ob__panel-name">{baseName(p.selectedKey)}</span>
              <Button size="sm" variant="ghost" onClick={() => p.onSelect(null)} aria-label="Close details">
                ×
              </Button>
            </div>
            {p.detailLoading && !p.detail && <Loading>Reading</Loading>}
            {p.detail && (
              <>
                {p.previewUrl && p.detail.contentType?.startsWith('image/') && (
                  <div className="ob__preview">
                    <img src={p.previewUrl} alt="" />
                  </div>
                )}
                <dl className="ob__kv">
                  <dt>Key</dt>
                  <dd className="mono">{p.detail.key}</dd>
                  <dt>Size</dt>
                  <dd>{bytes(p.detail.size)}</dd>
                  <dt>Type</dt>
                  <dd className="mono">{p.detail.contentType || 'unknown'}</dd>
                  <dt>Modified</dt>
                  <dd title={dateTime(p.detail.lastModified)}>{relativeTime(p.detail.lastModified)}</dd>
                  <dt>ETag</dt>
                  <dd className="mono">{p.detail.etag}</dd>
                  <dt>S3 URI</dt>
                  <dd className="mono">
                    s3://{p.bucket}/{p.detail.key}
                  </dd>
                  {p.retentionDays !== undefined && (
                    <>
                      <dt>Expires</dt>
                      <dd>{p.retentionDays === 0 ? 'Never' : `${p.retentionDays} days after upload`}</dd>
                    </>
                  )}
                </dl>
                <div className="ob__panel-actions">
                  <Button size="sm" variant="primary" onClick={() => p.onDownload(p.detail!.key)}>
                    Download
                  </Button>
                  <CopyButton text={`s3://${p.bucket}/${p.detail.key}`} label="Copy URI" />
                  <ConfirmButton label="Delete" variant="danger" question={`Delete ${baseName(p.detail.key)}?`} onConfirm={() => p.onDelete([p.detail!.key])} />
                </div>
              </>
            )}
          </aside>
        )}
      </div>
    </div>
  )
}
