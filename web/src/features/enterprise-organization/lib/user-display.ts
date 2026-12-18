export type UserDisplayInput = {
  displayName?: string | null
  username?: string | null
  userId?: number | null
}

export function formatEnterpriseUserPrimary(input: UserDisplayInput) {
  const displayName = input.displayName?.trim()
  if (displayName) return displayName
  const username = input.username?.trim()
  if (username) return username
  if (input.userId != null) return `#${input.userId}`
  return '-'
}

export function formatEnterpriseUserSecondary(
  input: UserDisplayInput,
  _t?: (key: string) => string
) {
  const username = input.username?.trim()
  const userId = input.userId

  if (username && userId != null) return `${username} · #${userId}`
  if (username) return username
  if (userId != null) return `#${userId}`
  return '-'
}
