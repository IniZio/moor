const http = require('http');
const dgram = require('dgram');
const { Resolver } = require('dns').promises;
const [UP_HOST, UP_PORT] = process.env.UP.split(':');
const AUTH = 'Basic ' + Buffer.from('x:' + process.env.UP_PASS).toString('base64');
const agent = new http.Agent({ keepAlive: false });
http.createServer((req, res) => {
  const h = { ...req.headers, 'proxy-authorization': AUTH, connection: 'close' };
  delete h['proxy-connection'];
  delete h['keep-alive'];
  const up = http.request({ host: UP_HOST, port: +UP_PORT, method: req.method, path: req.url, headers: h, agent }, (r) => {
    res.writeHead(r.statusCode, r.headers);
    r.pipe(res);
  });
  up.on('error', (e) => {
    if (!res.headersSent) res.writeHead(502);
    res.end('relay: ' + e.message);
  });
  req.pipe(up);
}).on('connect', (req, sock) => {
  sock.end('HTTP/1.1 405 Use the HTTPS proxy\r\n\r\n');
}).listen(8081, '0.0.0.0', () => console.log('relay on 8081'));

// Every name gets the redirect address, so the egress proxy judges it, except a sibling Box's single-label name,
// which Docker's DNS answers in .10 to .13 and nested containers then reach directly. Only A queries get an answer.
const REDIRECT = [198, 18, 0, 1];
const INNER = UP_HOST.split('.').slice(0, 3).join('.') + '.';
const docker = new Resolver({ timeout: 1000, tries: 1 });
docker.setServers(['127.0.0.11']);

async function addressOf(q) {
  const len = q[12];
  if (!len || q[13 + len] !== 0) return REDIRECT;
  const name = q.subarray(13, 13 + len).toString('latin1').toLowerCase();
  try {
    const sibling = (await docker.resolve4(name)).find((a) => {
      const last = +a.slice(INNER.length);
      return a.startsWith(INNER) && last >= 10 && last <= 13;
    });
    return sibling ? sibling.split('.').map(Number) : REDIRECT;
  } catch {
    return REDIRECT;
  }
}

const dns = dgram.createSocket('udp4');
dns.on('message', async (q, r) => {
  let end = 12;
  while (end < q.length && q[end] !== 0) end += q[end] + 1;
  end += 5;
  if (q.length < end || q.readUInt16BE(4) !== 1) return;
  const isA = q.readUInt16BE(end - 4) === 1 && q.readUInt16BE(end - 2) === 1;
  const head = Buffer.from(q.subarray(0, end));
  head[2] = 0x81 | (q[2] & 0x01);
  head[3] = 0x80;
  head.writeUInt16BE(isA ? 1 : 0, 6);
  head.writeUInt16BE(0, 8);
  head.writeUInt16BE(0, 10);
  const answer = isA ? Buffer.from([0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, ...(await addressOf(q))]) : Buffer.alloc(0);
  dns.send(Buffer.concat([head, answer]), r.port, r.address);
});
dns.bind(53, '0.0.0.0', () => console.log('dns on 53 answers sibling Boxes by address and every other name with the redirect address'));
