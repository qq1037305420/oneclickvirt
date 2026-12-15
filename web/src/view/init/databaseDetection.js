export function databaseRequestMatches(form, request) {
  return Object.entries(request).every(([key, value]) => form[key] === value)
}

export function applyDetectedDatabaseType(form, detected) {
  const type = String(detected?.type ?? '').trim().toLowerCase()
  if (type !== 'mysql' && type !== 'mariadb' && type !== 'postgres' && type !== 'postgresql') return false
  form.type = type === 'postgresql' ? 'postgres' : type
  return true
}

export function fillDatabasePort(form, type) {
  const port = String(form.port ?? '').trim()
  if (type === 'postgres' || type === 'postgresql') {
    if (!port || port === '3306') form.port = '5432'
  } else if (type === 'mysql' || type === 'mariadb') {
    if (!port || port === '5432') form.port = '3306'
  }
}

export function fillDatabaseDefaults(form, type) {
  fillDatabasePort(form, type)
  const username = String(form.username ?? '').trim()
  if (type === 'postgres' || type === 'postgresql') {
    if (!username || username === 'root') form.username = 'postgres'
  } else if (type === 'mysql' || type === 'mariadb') {
    if (!username || username === 'postgres') form.username = 'root'
  }
}
