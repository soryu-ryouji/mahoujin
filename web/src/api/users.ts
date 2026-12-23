import type { ListResponse } from '../types'
import { request } from './client'

export interface User {
  id: string
  username: string
  role: 'admin' | 'user'
  enabled: boolean
  expiresAt?: string | null
  jobCount: number
  lastActiveAt?: string | null
  createdAt: string
}

export interface UserToken {
  id: string
  name: string
  createdAt: string
}

type UserDraft = Pick<User, 'username' | 'role' | 'expiresAt'>
const userPath = (id: string) => `/users/${encodeURIComponent(id)}`

export const usersApi = {
  list: () => request<ListResponse<User>>('/users'),
  create: (draft: UserDraft) =>
    request<{ user: User; token: string }>('/users', { method: 'POST', body: JSON.stringify(draft) }),
  update: (id: string, changes: Partial<UserDraft & Pick<User, 'enabled'>>) =>
    request<User>(userPath(id), { method: 'PATCH', body: JSON.stringify(changes) }),
  remove: (id: string) => request<void>(userPath(id), { method: 'DELETE' }),
  tokens: (id: string) => request<ListResponse<UserToken>>(`${userPath(id)}/tokens`),
  issue: (id: string, name: string, reset: boolean) =>
    request<{ token: string }>(`${userPath(id)}/tokens`, { method: 'POST', body: JSON.stringify({ name, reset }) }),
  revoke: (id: string, tokenId: string) =>
    request<void>(`${userPath(id)}/tokens/${encodeURIComponent(tokenId)}`, { method: 'DELETE' }),
}
