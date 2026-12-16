import request from '@/utils/request'

const normalizedScope = (scope) => (scope === 'admin' || scope === 'share' || scope === 'provision' ? scope : 'user')

const consoleApiPath = ({ scope, instanceId, shareToken }) => {
  switch (normalizedScope(scope)) {
    case 'admin':
      return `/v1/admin/instances/${encodeURIComponent(instanceId)}/console`
    case 'provision':
      return `/v1/public/provision-console/${encodeURIComponent(instanceId)}`
    case 'share':
      return `/v1/public/instance-shares/${encodeURIComponent(shareToken || '')}/console`
    default:
      return `/v1/user/instances/${encodeURIComponent(instanceId)}/console`
  }
}

const consoleSocketPath = ({ scope, instanceId, shareToken }) => {
  switch (normalizedScope(scope)) {
    case 'admin':
      return `/api/v1/admin/instances/${encodeURIComponent(instanceId)}/console`
    case 'provision':
      return `/api${consoleApiPath({ scope, instanceId })}`
    case 'share':
      return `/api/v1/public/instance-shares/${encodeURIComponent(shareToken || '')}/console`
    default:
      return `/api/v1/user/instances/${encodeURIComponent(instanceId)}/console`
  }
}

// Both capability requests and sockets go through the browser's origin.
const getConsoleWebSocketBase = () => `${window.location.protocol === 'https:' ? 'wss:' : 'ws:'}//${window.location.host}`

const consoleSocketURL = (options, suffix, protocol = '') => {
  const params = []
  if (protocol) params.push(`protocol=${encodeURIComponent(protocol)}`)
  const query = params.length ? `?${params.join('&')}` : ''
  return `${getConsoleWebSocketBase()}${consoleSocketPath(options)}${suffix}${query}`
}

export const getScopedInstanceConsoleInfo = async (options) => {
  if (options.scope !== 'provision') return request({ url: consoleApiPath(options), method: 'get' })
  const response = await fetch(consoleSocketPath(options), { cache: 'no-store', credentials: 'same-origin' })
  const data = await response.json().catch(() => ({}))
  if (!response.ok) throw new Error(data.msg || `控制台不可用 (HTTP ${response.status})`)
  return data
}

export const exchangeProvisionConsoleTicket = (instanceId, ticket) => fetch(
  `${consoleSocketPath({ scope: 'provision', instanceId })}/session`,
  {
    method: 'POST', cache: 'no-store', credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ticket })
  }
)

export const repairScopedInstanceConsole = (options) => request({
  url: `${consoleApiPath(options)}/repair`,
  method: 'post'
})

export const getScopedInstanceConsoleWsUrl = (options, protocol = '') => (
  consoleSocketURL(options, '/ws', protocol)
)

export const getScopedInstanceConsoleTerminalWsUrl = (options, protocol = '') => (
  consoleSocketURL(options, '/terminal/ws', protocol)
)

export const getScopedInstanceConsoleSpiceAssetUrl = (options, asset = 'spice_auto.html') => {
  const socketPath = `${consoleSocketPath(options)}/spice-ws`
  const encodedAsset = String(asset).split('/').map(encodeURIComponent).join('/')
  return `${consoleSocketPath(options)}/spice/${encodedAsset}?path=${encodeURIComponent(socketPath)}`
}
