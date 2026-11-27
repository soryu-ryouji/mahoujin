import type { ApiErrorBody } from '../types'

export const API_BASE = '/api/v1'
export const TOKEN_STORAGE_KEY = 'mahoujin.api.token'

export class ApiError extends Error {
  readonly code: string
  readonly status: number

  constructor(code: string, message: string, status: number) {
    super(message)
    this.name = 'ApiError'
    this.code = code
    this.status = status
  }
}

export function getStoredToken(): string {
  return localStorage.getItem(TOKEN_STORAGE_KEY) ?? ''
}

export function storeToken(token: string): void {
  if (token) localStorage.setItem(TOKEN_STORAGE_KEY, token)
  else localStorage.removeItem(TOKEN_STORAGE_KEY)
}

interface RequestOptions extends RequestInit {
  auth?: boolean
  rawPath?: boolean
}

async function parseError(response: Response): Promise<ApiError> {
  let code = `HTTP_${response.status}`
  let message = response.statusText || `请求失败（${response.status}）`

  try {
    const body = (await response.json()) as Partial<ApiErrorBody>
    if (body.error?.code) code = body.error.code
    if (body.error?.message) message = body.error.message
  } catch {
    // 非 JSON 错误响应保留 HTTP 状态信息。
  }

  return new ApiError(code, message, response.status)
}

export async function apiFetch(path: string, options: RequestOptions = {}): Promise<Response> {
  const { auth = true, rawPath = false, ...init } = options
  const headers = new Headers(init.headers)
  const token = getStoredToken()

  if (auth && token) headers.set('Authorization', `Bearer ${token}`)
  if (init.body && !headers.has('Content-Type')) headers.set('Content-Type', 'application/json')

  let response: Response
  try {
    response = await fetch(rawPath ? path : `${API_BASE}${path}`, { ...init, headers })
  } catch (error) {
    if (error instanceof ApiError) throw error
    throw new ApiError('NETWORK_ERROR', '无法连接 Mahoujin API，请检查服务是否可用。', 0)
  }

  if (!response.ok) {
    const apiError = await parseError(response)
    if (response.status === 401 && auth) {
      storeToken('')
      window.dispatchEvent(new CustomEvent('mahoujin:unauthorized'))
    }
    throw apiError
  }

  return response
}

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const response = await apiFetch(path, options)
  if (response.status === 204) return undefined as T
  const text = await response.text()
  return (text ? JSON.parse(text) : undefined) as T
}

export function resolveArtifactUrl(url: string): string {
  const value = url.trim()
  if (!value) throw new ApiError('INVALID_ARTIFACT_URL', '产物地址为空。', 0)
  if (/^https?:\/\//i.test(value)) {
    throw new ApiError('INVALID_ARTIFACT_URL', '产物地址必须是同源的相对路径。', 0)
  }
  if (value.startsWith('/')) return value
  if (value.startsWith('api/')) return `/${value}`
  return `${API_BASE}/${value.replace(/^\.?\//, '')}`
}

export async function fetchArtifact(url: string): Promise<Blob> {
  const response = await apiFetch(resolveArtifactUrl(url), { rawPath: true })
  return response.blob()
}
