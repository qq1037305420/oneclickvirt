const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const vm = require('node:vm')

function fixture(view, endpoint, prefix, overrides = {}) {
  const html = fs.readFileSync(path.join(__dirname, '../oneclickvirt/templates', (prefix || view) + '.html'), 'utf8')
  const script = html.match(/<script>([\s\S]+)<\/script>/)[1]
  const nodes = new Map()
  const requests = []
  const node = () => ({
    children: [],
    textContent: '',
    append(...items) { this.children.push(...items) },
    appendChild(item) { this.append(item) },
    replaceChildren() { this.children = [] },
    insertRow() { const row = node(); this.append(row); return row },
    insertCell() { const cell = node(); this.append(cell); return cell },
  })
  const panel = {
    dataset: { ocvApi: endpoint, ocvId: '841', ocvPrefix: prefix },
    querySelector(selector) {
      if (!nodes.has(selector)) nodes.set(selector, node())
      return nodes.get(selector)
    },
  }
  const values = {
    getinfo: {instance_name: 'VM 41', public_ipv6: '2001:db8::41'},
    ipv6info: {address:'2001:db8::41',canApply:false,status:'assigned'},
    ipv6apply: {canApply:false,status:'queued'},
    natlist: [
      {id: 1, hostPort: 10011, guestPort: 22, ipv6Enabled: false},
      {id: 2, hostPort: 10012, guestPort: 443, status: 'active', ipv6Enabled: true, description: '<b>plain text</b>'},
    ],
    ...overrides,
  }
  const context = vm.createContext({
    URL, URLSearchParams,
    setTimeout: () => 1, clearTimeout: () => {},
    document: {
      // Magic Finance may evaluate scripts separately from the returned HTML.
      currentScript: null,
      querySelectorAll(selector) {
        assert.equal(selector, `[data-ocv-view="${view}"]:not([data-ocv-mounted])`)
        return panel.dataset.ocvMounted ? [] : [panel]
      },
      createElement: node,
    },
    location: {origin: 'http://billing.example.test', href: 'http://billing.example.test/client/841'},
    async fetch(url, options) {
      assert.equal(options.credentials, 'same-origin')
      assert.equal(options.redirect, 'error')
      assert.equal(options.body.has('id'), false)
      const func = options.body.get('func')
      requests.push([url.pathname, url.searchParams.get('s'), func])
      return {ok: true, json: async () => ({status: '200', data: {status: 'success', data: values[func]}})}
    },
  })
  return {html, panel, requests, run: () => vm.runInContext(script, context)}
}
const flush = () => new Promise(resolve => setImmediate(resolve))

async function main() {
  const info = fixture('info', '/provision/custom/841')
  assert.match(info.html, /\{\$initial_instance_name\|raw\}/)
  for (const view of ['info', 'nat', 'ipv6', 'proxy']) {
    const html = fs.readFileSync(path.join(__dirname, '../oneclickvirt/templates', view + '.html'), 'utf8')
    assert.match(html, /class="container-fluid"/)
    assert.match(html, /class="card shadow"/)
    assert.match(html, /class="table table-bordered table-sm/)
    assert.doesNotMatch(html, /innerHTML|data-value=".*password/)
  }
  info.run()
  info.run()
  await flush()
  assert.deepEqual(info.requests, [['/provision/custom/841', null, 'getinfo']])
  assert.equal(info.panel.querySelector('#info-name').textContent, 'VM 41')
  assert.equal(info.panel.querySelector('#info-ipv6').textContent, '2001:db8::41')

  const ipv6 = fixture('ipv6', '/index.php?s=/provision/custom/841')
  ipv6.run()
  await flush()
  assert.deepEqual(ipv6.requests, [['/index.php', '/provision/custom/841', 'ipv6info']])
  assert.equal(ipv6.panel.querySelector('[data-address]').textContent, '2001:db8::41')
  assert.equal(ipv6.panel.querySelector('[data-apply]').disabled, true)
  assert.doesNotMatch(ipv6.html, /ipv6list|ipv6add|ipv6del|guestPort/i)

  const available = fixture('ipv6', '/provision/custom/841', undefined,
    {ipv6info: {canApply:true,status:'available'}})
  available.run()
  await flush()
  assert.equal(available.panel.querySelector('[data-address]').textContent, '未分配')
  assert.equal(available.panel.querySelector('[data-apply]').disabled, false)
  await available.panel.querySelector('[data-apply]').onclick()
  assert.deepEqual(available.requests, [
    ['/provision/custom/841', null, 'ipv6info'], ['/provision/custom/841', null, 'ipv6apply'],
  ])
  assert.equal(available.panel.querySelector('[data-apply]').disabled, true)

  const nat = fixture('ports', '/provision/custom/841', 'nat')
  nat.run()
  await flush()
  assert.deepEqual(nat.requests, [['/provision/custom/841', null, 'natlist']])
  assert.equal(nat.panel.querySelector('tbody').children.length, 2)

  const otherOrigin = fixture('info', 'https://other.example.test/provision/custom/841')
  otherOrigin.run()
  await flush()
  assert.deepEqual(otherOrigin.requests, [])
  assert.match(otherOrigin.panel.querySelector('#info-msg').textContent, /地址无效/)
}
main().catch(error => { console.error(error); process.exitCode = 1 })
