import assert from 'node:assert/strict';
import { generateKeyPairSync, randomUUID } from 'node:crypto';
import test from 'node:test';
import { decodeSubscription, parseRealityLink } from '../lib/reality-profile.mjs';

const id = randomUUID();
const publicKey = generateKeyPairSync('x25519').publicKey.export({ format: 'jwk' }).x;
const reality = `vless://${id}@fixture.example:443?security=reality&type=tcp&flow=xtls-rprx-vision&sni=www.example.org&fp=firefox&pbk=${publicKey}&sid=01ab#%F0%9F%87%AB%F0%9F%87%AE`;
const mixed = `# fixture\r\n${reality}\r\ntrojan://fixture.example?security=tls\r\n`;

test('preserves profile fields and detects the provider country flag', () => {
    assert.deepEqual(parseRealityLink(reality), {
        host: 'fixture.example', serverPort: 443, id, flow: 'xtls-rprx-vision',
        serverName: 'www.example.org', fingerprint: 'firefox', publicKey, shortId: '01ab',
        spiderX: undefined, country: 'FI',
    });
});

test('recognizes plain and Base64 lists without selecting other protocols', () => {
    const plain = decodeSubscription(mixed);
    const encoded = decodeSubscription(Buffer.from(mixed).toString('base64'));
    assert.equal(plain.received, 2);
    assert.equal(plain.profiles.length, 1);
    assert.equal(plain.format, 'uri-list');
    assert.equal(encoded.format, 'base64-uri-list');
    assert.deepEqual(encoded.profiles, plain.profiles);
});

test('rejects ambiguous, unsupported and malformed data without discarding valid peers', () => {
    assert.throws(() => parseRealityLink(reality.replace('&fp=firefox', '&fp=firefox&fingerprint=chrome')));
    assert.throws(() => parseRealityLink(reality.replace('&type=tcp', '&type=xhttp')));
    assert.throws(() => decodeSubscription('<html>error</html>'));
    const result = decodeSubscription(`${reality}\n${reality.replace('&sid=01ab', '&sid=bad')}`);
    assert.equal(result.profiles.length, 1);
    assert.equal(result.unsupported, 1);
    assert.deepEqual(result.rejected, { 'short-id': 1 });
});

test('handles plain labels and standard Base64 padding while preserving secure verification', () => {
    const encodedKey = encodeURIComponent(Buffer.from(publicKey, 'base64url').toString('base64'));
    const providerLink = `${reality.replace(publicKey, encodedKey).split('#')[0]}&allowInsecure=0&packetEncoding=xudp#Finland Reality`;
    assert.equal(parseRealityLink(providerLink).publicKey, publicKey);
    assert.equal(parseRealityLink(providerLink).country, 'FI');
    assert.throws(() => parseRealityLink(providerLink.replace('allowInsecure=0', 'allowInsecure=1')), /insecure-verification/);
});
