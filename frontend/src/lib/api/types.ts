export interface User {
  userId: string
  workspaceId: string
  username: string
  email: string
  fullName: string
  isAdmin: boolean
  createdAt: string
}

export interface Workspace {
  workspaceId: string
  slug: string
  name: string
  createdAt: string
}

export interface AuthResponse {
  /** Only for a client that did not ask for a cookie session; the browser never holds it. */
  token?: string
  user: User
  workspace: Workspace
  expiresAt: string
  /** The session reaches nothing but the change of its password. */
  passwordChangeRequired?: boolean
  /** An admin signed in with a weak password. */
  weakAdminPassword?: boolean
}
