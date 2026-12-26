import { api, fileBody } from './api'
type Package = { package_id: number; status: string; error_message?: string }
type Progress = (status: string) => void
const size = 5 * 1024 * 1024
export async function upload(file: File, status: Progress, signal: AbortSignal) {
  if (!file.size || file.size > 200 * 1024 ** 2 || !file.name.toLowerCase().endsWith('.zip'))
    throw Error('请选择不超过 200 MiB 的非空 ZIP 包')
  if (file.size <= size) {
    status('正在上传游戏包…')
    return api<Package>('/game/uploadGame', fileBody(file), signal)
  }
  const { default: Spark } = await import('spark-md5')
  const blocks = Math.ceil(file.size / size)
  const hasher = new Spark.ArrayBuffer()
  const part = (i: number) => file.slice(i * size, (i + 1) * size)
  for (let i = 0; i < blocks; i++) {
    signal.throwIfAborted()
    status('检查游戏包 ' + (i + 1) + ' / ' + blocks)
    hasher.append(await part(i).arrayBuffer())
  }
  const { upload_id, uploaded_chunks } = await api<{ upload_id: string; uploaded_chunks: number[] | null }>(
    '/game/chunk/init',
    {
      filename: file.name,
      file_size: file.size,
      file_hash: hasher.end(),
      chunk_size: size,
      total_chunks: blocks,
    },
    signal,
  )
  const done = new Set(uploaded_chunks)
  // 服务端读写整份分片会话，串行上传避免覆盖进度。
  for (let i = 0; i < blocks; i++) {
    if (done.has(i)) continue
    const data = new FormData(),
      chunk = part(i)
    data.append('upload_id', upload_id)
    data.append('chunk_index', String(i))
    data.append('chunk_hash', Spark.ArrayBuffer.hash(await chunk.arrayBuffer()))
    data.append('file', chunk, 'part.zip')
    status('上传分片 ' + (done.size + 1) + ' / ' + blocks)
    await api('/game/chunk/upload', data, signal)
    done.add(i)
  }
  status('正在合并分片…')
  return api<Package>('/game/chunk/complete', { upload_id }, signal)
}
export async function waitReady(package_id: number, status: Progress, signal: AbortSignal) {
  for (let attempt = 0; attempt < 100; attempt++) {
    const data = await api<Package>('/game/packageStatus', { package_id }, signal)
    if (data.status === 'READY') return
    if (data.status === 'FAILED') {
      if (data.error_message === 'expected nonempty index.html at archive root')
        throw Error('请将非空的 index.html 放在 ZIP 根目录，重新打包后上传。')
      throw Error('游戏包校验未通过' + (data.error_message ? ' · ' + data.error_message : ''))
    }
    if (data.status === 'PUBLISHED') throw Error('该包已经发布，请检查我的作品')
    status(data.status === 'UPLOADED' ? '等待服务器处理…' : '正在校验游戏资源…')
    await new Promise((r) => setTimeout(r, attempt < 5 ? 800 : 2500))
  }
  throw Error('服务器仍在处理，请稍后重试查询')
}
