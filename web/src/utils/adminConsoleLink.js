// A billing link can select only a numeric instance on a fixed admin route.
// It is not a redirect URL or an authorization token.
export function adminConsoleInstanceId(value) {
  if (typeof value !== 'string' || !/^[1-9][0-9]{0,9}$/.test(value)) return ''
  return Number(value) <= 4294967295 ? value : ''
}
