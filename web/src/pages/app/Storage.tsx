import { useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { api, ApiError } from '../../api/client'
import type { StorageListing, StorageObject } from '../../api/types'
import { ObjectBrowser, type Upload } from '../../components/storage/ObjectBrowser'
import { useToast } from '../../ui/Toast/Toast'
import { useApp } from '../AppDetail'

/**
 * The Storage tab. Listing, folders and deletes go through the control
 * plane; downloads and uploads use presigned URLs so the bytes go straight
 * between the browser and S3.
 */
export function Storage() {
  const { app } = useApp()
  const toast = useToast()
  const [params, setParams] = useSearchParams()
  const prefix = params.get('prefix') ?? ''

  const [listing, setListing] = useState<StorageListing | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [selectedKey, setSelectedKey] = useState<string | null>(null)
  const [detail, setDetail] = useState<StorageObject | null>(null)
  const [detailLoading, setDetailLoading] = useState(false)
  const [previewUrl, setPreviewUrl] = useState<string | null>(null)
  const [checked, setChecked] = useState<Set<string>>(new Set())
  const [uploads, setUploads] = useState<Upload[]>([])
  const seq = useRef(0)

  const load = useCallback(
    async (token?: string) => {
      setLoading(true)
      try {
        const page = await api.storageList(app.name, prefix, token)
        setListing((prev) =>
          token && prev ? { ...page, prefixes: [...prev.prefixes, ...page.prefixes], objects: [...prev.objects, ...page.objects] } : page,
        )
        setError(null)
      } catch (e) {
        setError(e instanceof ApiError ? e.message : 'Could not list the bucket.')
      } finally {
        setLoading(false)
      }
    },
    [app.name, prefix],
  )

  useEffect(() => {
    setListing(null)
    setChecked(new Set())
    setSelectedKey(null)
    void load()
  }, [load])

  // Details panel: HEAD the object, and fetch a preview URL for images.
  useEffect(() => {
    setDetail(null)
    setPreviewUrl(null)
    if (!selectedKey) return
    let cancelled = false
    setDetailLoading(true)
    ;(async () => {
      try {
        const info = await api.storageHead(app.name, selectedKey)
        if (cancelled) return
        setDetail(info)
        if (info.contentType?.startsWith('image/') && info.size < 8_000_000) {
          const p = await api.storagePresign(app.name, { key: selectedKey, method: 'GET' })
          if (!cancelled) setPreviewUrl(p.url)
        }
      } catch (e) {
        if (!cancelled) toast.fail(e instanceof ApiError ? e.message : 'Could not read the object.')
      } finally {
        if (!cancelled) setDetailLoading(false)
      }
    })()
    return () => {
      cancelled = true
    }
  }, [app.name, selectedKey, toast])

  const fail = (e: unknown, fallback: string) => toast.fail(e instanceof ApiError ? e.message : fallback)

  function navigate(p: string) {
    setParams(p ? { prefix: p } : {})
  }

  async function download(key: string) {
    try {
      const p = await api.storagePresign(app.name, { key, method: 'GET' })
      const a = document.createElement('a')
      a.href = p.url
      a.rel = 'noreferrer'
      document.body.appendChild(a)
      a.click()
      a.remove()
    } catch (e) {
      fail(e, 'Could not prepare the download.')
    }
  }

  function uploadFiles(files: File[]) {
    for (const f of files) {
      const id = `${Date.now()}-${++seq.current}`
      const key = prefix + f.name
      setUploads((u) => [{ id, key, size: f.size, progress: 0, status: 'uploading' }, ...u])
      void (async () => {
        try {
          const contentType = f.type || 'application/octet-stream'
          const p = await api.storagePresign(app.name, { key, method: 'PUT', contentType, size: f.size })
          await putWithProgress(p.url, f, contentType, (pct) => setUploads((u) => u.map((x) => (x.id === id ? { ...x, progress: pct } : x))))
          setUploads((u) => u.map((x) => (x.id === id ? { ...x, progress: 100, status: 'done' } : x)))
          await load()
        } catch (e) {
          const msg = e instanceof ApiError ? e.message : e instanceof Error ? e.message : 'Upload failed.'
          setUploads((u) => u.map((x) => (x.id === id ? { ...x, status: 'error', error: msg } : x)))
        }
      })()
    }
  }

  return (
    <ObjectBrowser
      bucket={listing?.bucket ?? app.storageBucket ?? ''}
      prefix={prefix}
      prefixes={listing?.prefixes ?? []}
      objects={listing?.objects ?? []}
      loading={loading}
      error={error}
      nextToken={listing?.nextToken}
      onMore={() => void load(listing?.nextToken)}
      onNavigate={navigate}
      onRefresh={() => void load()}
      selectedKey={selectedKey}
      onSelect={setSelectedKey}
      detail={detail}
      detailLoading={detailLoading}
      previewUrl={previewUrl}
      checked={checked}
      onCheck={(k, on) =>
        setChecked((s) => {
          const n = new Set(s)
          if (on) n.add(k)
          else n.delete(k)
          return n
        })
      }
      onCheckAll={(on) => setChecked(on ? new Set((listing?.objects ?? []).map((o) => o.key)) : new Set())}
      uploads={uploads}
      onUploadFiles={uploadFiles}
      onDismissUpload={(id) => setUploads((u) => u.filter((x) => x.id !== id))}
      onDownload={(k) => void download(k)}
      onDelete={async (keys) => {
        try {
          const r = await api.storageDelete(app.name, keys)
          toast.notify(`Deleted ${r.deleted} ${r.deleted === 1 ? 'object' : 'objects'}.`)
          setChecked(new Set())
          if (selectedKey && keys.some((k) => selectedKey === k || (k.endsWith('/') && selectedKey.startsWith(k)))) setSelectedKey(null)
          await load()
        } catch (e) {
          fail(e, 'Could not delete.')
        }
      }}
      onCreateFolder={async (name) => {
        try {
          await api.storageFolder(app.name, prefix + name)
          toast.notify(`Created ${name}/.`)
          await load()
        } catch (e) {
          fail(e, 'Could not create the folder.')
          throw e
        }
      }}
      retentionDays={app.storageRetentionDays}
    />
  )
}

/** PUT a file to a presigned URL with progress events. */
function putWithProgress(url: string, file: File, contentType: string, onProgress: (pct: number) => void): Promise<void> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('PUT', url)
    xhr.setRequestHeader('Content-Type', contentType)
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress(Math.round((e.loaded / e.total) * 100))
    }
    xhr.onload = () => (xhr.status >= 200 && xhr.status < 300 ? resolve() : reject(new Error(xhr.status === 403 ? 'The upload link expired or was refused. Try again.' : `Upload failed (${xhr.status}).`)))
    xhr.onerror = () => reject(new Error('The upload could not reach storage. Check your connection and try again.'))
    xhr.send(file)
  })
}
