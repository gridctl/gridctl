// Standard library only: the Linux guest receives this file on stdin.
const fs = require('node:fs')
const crypto = require('node:crypto')
const {spawnSync} = require('node:child_process')
const path = require('node:path')
const net = require('node:net')
const {performance} = require('node:perf_hooks')

const hash = data => crypto.createHash('sha256').update(data).digest('hex')
// Exact gridctl init output in demo, including comments, starting at rc.11.
const scaffoldHash = '507f9d4b4829612818cb1db2fcdc5f332dfb1b5e087d0eb89b271a2ef870a741'
const options = {timeout:30000, killSignal:'SIGKILL', maxBuffer:1024*1024, encoding:'utf8'}
const readinessMs = 120000

function check(ok) {
  if (!ok) throw new Error('contract')
}

function isolated(env, exists) {
  check(!['DOCKER_HOST','CONTAINER_HOST','DOCKER_CONTEXT','CONTAINER_CONNECTION','GRIDCTL_RUNTIME']
    .some(key => env[key]))
  check(!['/var/run/docker.sock', '/run/docker.sock', '/run/podman/podman.sock',
          `/run/user/${process.getuid()}/podman/podman.sock`].some(exists))
}

function childEnv(root) {
  return {
    PATH:path.dirname(process.execPath)+':/usr/bin:/bin:/usr/sbin:/sbin',
    HOME:root+'/home', GRIDCTL_HOME:root+'/grid', TMPDIR:root+'/tmp',
    XDG_CACHE_HOME:root+'/cache', npm_config_cache:root+'/npm',
    npm_config_registry:'https://registry.npmjs.org/', NO_COLOR:'1'
  }
}

function observe(report, version, source, port, run, scaffold, ready, released) {
  let started = false
  let stage = 'version'
  function cli(name, ...args) {
    stage = name
    const expected = name === 'validate' ? 2 : 0
    const {status, stdout, stderr} = run(name, args, name === 'apply' ? readinessMs : options.timeout)
    report.steps.push({name, expected, observed:status ?? 'unknown'})
    if (name === 'apply' && status === null) report.result = 'BLOCKED'
    if (status !== expected && name === 'apply' &&
        /registry\.npmjs\.org/.test(stderr+stdout) && /EAI_AGAIN|ENETUNREACH|E503/.test(stderr+stdout)) {
      report.result = 'BLOCKED'
      stage = 'registry'
    }
    check(status === expected)
    return stdout.trim()
  }
  report.cleanup = 'not_needed'
  try {
    const output = cli('version','version')
    const commit = output.match(/^\s*commit: ([a-f0-9]{7,40})$/m)?.[1]
    check(['gridctl '+version, 'gridctl v'+version].includes(output.split('\n')[0]) &&
          commit && source.startsWith(commit))
    report.cli = version
    report.commit = commit
    cli('init','init')
    stage = 'scaffold'
    check(hash(scaffold()) === scaffoldHash)
    const validation = JSON.parse(cli('validate','validate','stack.yaml','--format','json'))
    check(validation.valid === true && validation.errorCount === 0 && validation.warningCount === 1 &&
          validation.issues.length === 1 && validation.issues[0].field === 'gateway.auth' &&
          validation.issues[0].severity === 'warning' &&
          validation.issues[0].message === 'no authentication configured \u2014 gateway is publicly accessible')
    stage = 'scaffold'
    check(hash(scaffold()) === scaffoldHash)
    started = true
    // Daemon-mode apply already waits for /ready. Share one startup budget.
    const deadline = performance.now() + readinessMs
    cli('apply','apply','stack.yaml','--port',String(port))
    stage = 'readiness'
    const remaining = Math.floor(deadline - performance.now())
    check(remaining > 0 && ready(remaining))
    check(/^\s*everything\s+local-process\s+.*\shealthy\s*$/m.test(cli('status','status')))
    const status = JSON.parse(cli('structured','status','--json'))
    const gateway = status.gateways[0]
    const server = status.mcp_servers[0]
    check(status.gateways.length === 1 && gateway.name === 'demo' && gateway.port === port &&
          gateway.status === 'running' && gateway.binary_version === version)
    report.daemon = version
    // The scaffold starts one local replica. Its server-level health may be absent.
    check(status.mcp_servers.length === 1 && server.stack === 'demo' && server.name === 'everything' &&
          server.localProcess === true && Array.isArray(server.replicas) && server.replicas.length === 1)
    const [replica] = server.replicas
    check(replica.healthy === true && replica.execution.runtime === 'process')
    const found = cli('search','tools','search','echo')
    check(/\beverything__echo\b/.test(found) && found.includes('1 matched, 1 shown'))
    check(/^\s*everything\s+2\s+✓ pinned\b/m.test(cli('pins','pins','list')))
    check(cli('echo','call','everything__echo','{"message":"hello from gridctl"}') === 'Echo: hello from gridctl')
    report.result = 'PASS'
  } catch {
    report.result = report.result || 'FAIL'
    report.failure = stage
  } finally {
    if (started) {
      report.cleanup = 'failed'
      let destroyed = false
      try {
        stage = 'destroy'
        check(hash(scaffold()) === scaffoldHash)
        cli('destroy','destroy','stack.yaml')
        destroyed = true
      } catch {}
      try {
        if (released() && destroyed) report.cleanup = 'confirmed'
      } catch {}
      if (report.cleanup !== 'confirmed' && report.result === 'PASS') {
        report.result = 'FAIL'
        report.failure = destroyed ? 'port_release' : 'destroy'
      }
    }
  }
}

// A separate bounded process lets the synchronous driver poll only /ready
// and confirm that the same loopback port can be bound again after destroy.
function probe(port, env, release, timeout) {
  const code = release ? `
    const server = require('node:net').createServer()
    server.on('error', () => setTimeout(listen, 200))
    function listen() { server.listen(${port}, '127.0.0.1', () => server.close()) }
    listen()` : `
    function poll() {
      const req = require('node:http').get('http://127.0.0.1:${port}/ready', res => {
        res.resume()
        if (res.statusCode === 200) process.exit(0)
        if (res.statusCode !== 503) process.exit(1)
        setTimeout(poll, 500)
      })
      req.on('error', () => setTimeout(poll, 500))
      req.setTimeout(2000, () => req.destroy())
    }
    poll()`
  return spawnSync(process.execPath, ['-e',code], {...options,env,timeout}).status === 0
}

async function freePort() {
  const server = net.createServer()
  const port = await new Promise((resolve,reject) => {
    server.once('error',reject)
    server.listen(0,'127.0.0.1',() => resolve(server.address().port))
  })
  await new Promise(resolve => server.close(resolve))
  return port === 8180 ? freePort() : port
}

async function main(report) {
  process.umask(0o077)
  const [binary, digest, version, source, target, outerNetwork] = process.argv.slice(2)
  report.failure = 'isolation'
  check(process.getuid() !== 0 && path.isAbsolute(binary))
  isolated(process.env, fs.existsSync)
  if (target === 'linux') {
    check(process.platform === 'linux' && process.arch === 'x64' && process.getuid() === 1000)
    check(outerNetwork && fs.readlinkSync('/proc/self/ns/net') !== outerNetwork)
    check(fs.readFileSync('/proc/self/mountinfo','utf8').includes(' /gridctl ro,'))
    check(fs.existsSync('/.dockerenv') && !fs.existsSync('/github/workspace'))
    check(/^CapEff:\s+0+$/m.test(fs.readFileSync('/proc/self/status','utf8')))
  } else {
    check(process.platform === 'darwin' && process.arch === 'arm64')
  }
  report.execution_user = 'non-root'
  report.installed_sha256 = hash(fs.readFileSync(binary))
  check(report.installed_sha256 === digest)
  const root = fs.mkdtempSync(process.cwd()+'/lab-')
  try {
    const env = childEnv(root)
    const cwd = root+'/demo'
    for (const dir of [cwd, env.HOME, env.GRIDCTL_HOME, env.TMPDIR, env.XDG_CACHE_HOME, env.npm_config_cache]) {
      fs.mkdirSync(dir)
      check(!fs.readdirSync(dir).length)
    }
    report.failure = 'runtime'
    report.node = process.versions.node
    check(report.node === '24.14.0')
    for (const tool of ['npm','npx']) {
      const result = spawnSync(tool,['--version'],{...options,cwd,env})
      check(result.status === 0 && /^\d+\.\d+\.\d+$/.test(result.stdout.trim()))
      report[tool] = result.stdout.trim()
    }
    const port = await freePort()
    const scaffold = () => {
      const file = cwd+'/stack.yaml'
      check(fs.lstatSync(file).isFile() && fs.statSync(file).size < 16384)
      return fs.readFileSync(file)
    }
    delete report.failure
    observe(report,version,source,port,(name,args,timeout) => {
      check(hash(fs.readFileSync(binary)) === digest)
      return spawnSync(binary,args,{...options,cwd,env,timeout})
    },scaffold,timeout=>probe(port,env,false,timeout),()=>probe(port,env,true,10000))
  } finally {
    fs.rmSync(root,{recursive:true,force:true})
  }
}

// Entry point
const report = {steps:[]}
main(report).catch(() => {
  if (!report.failure) report.failure = 'lab_cleanup'
  if (!report.result || report.result === 'PASS') report.result = report.failure === 'runtime' ? 'BLOCKED' : 'FAIL'
  report.cleanup = 'failed'
}).finally(() => process.stdout.write(JSON.stringify(report)))
