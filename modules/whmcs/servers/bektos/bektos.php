<?php
/**
 * bektOS provisioning module for WHMCS.
 *
 * Install: copy this folder to <whmcs>/modules/servers/bektos/, add a server of type "bektOS"
 * (hostname = panel host name, username/password = a bektOS admin account), then create a product
 * with module "bektOS". The account must not use 2FA: a dedicated admin account is recommended.
 *
 * Actions: create (site + customer login + optional package), terminate (site + customer login),
 * suspend and unsuspend the site, and test the connection.
 */

if (!defined('WHMCS')) {
    die('This file cannot be accessed directly');
}

function bektos_MetaData()
{
    return ['DisplayName' => 'bektOS', 'APIVersion' => '1.1', 'RequiresServer' => true];
}

function bektos_ConfigOptions()
{
    return [
        'Site type' => ['Type' => 'dropdown', 'Options' => 'wordpress,static', 'Default' => 'wordpress', 'Description' => 'What to create for each order'],
        'Package' => ['Type' => 'text', 'Size' => '30', 'Description' => 'bektOS package name (optional, created on the panel first)'],
    ];
}

/** Sends one request to the panel. Returns [httpCode, decodedJson|null, error|null]. */
function bektos_request(array $params, $method, $path, $body = null, &$jar = null)
{
    $host = preg_replace('/[^A-Za-z0-9.\-]/', '', (string) $params['serverhostname']);
    if ($host === '') {
        return [0, null, 'Server hostname is empty'];
    }
    $url = 'https://' . $host . '/api/v1' . $path;
    $ch = curl_init($url);
    $headers = ['Content-Type: application/json', 'X-Requested-With: whmcs'];
    curl_setopt_array($ch, [
        CURLOPT_CUSTOMREQUEST => $method,
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_TIMEOUT => 600,
        CURLOPT_SSL_VERIFYPEER => true,
        CURLOPT_SSL_VERIFYHOST => 2,
        CURLOPT_HTTPHEADER => $headers,
        CURLOPT_HEADER => true,
    ]);
    if ($jar) {
        curl_setopt($ch, CURLOPT_COOKIE, $jar);
    }
    if ($body !== null) {
        curl_setopt($ch, CURLOPT_POSTFIELDS, json_encode($body));
    }
    $raw = curl_exec($ch);
    if ($raw === false) {
        $e = curl_error($ch);
        curl_close($ch);
        return [0, null, $e];
    }
    $code = curl_getinfo($ch, CURLINFO_HTTP_CODE);
    $hs = curl_getinfo($ch, CURLINFO_HEADER_SIZE);
    curl_close($ch);
    $head = substr($raw, 0, $hs);
    if (preg_match('/^Set-Cookie:\s*(bektos_session=[^;]+)/mi', $head, $m)) {
        $jar = $m[1];
    }
    $json = json_decode(substr($raw, $hs), true);
    return [$code, $json, null];
}

/** Logs in and returns the session cookie, or a string starting with "ERR:". */
function bektos_login(array $params)
{
    $jar = null;
    list($code, $json, $err) = bektos_request($params, 'POST', '/login', ['username' => $params['serverusername'], 'password' => $params['serverpassword']], $jar);
    if ($err) {
        return 'ERR:' . $err;
    }
    if ($code !== 200 || !$jar) {
        return 'ERR:login failed (' . $code . ') ' . ($json['error'] ?? '');
    }
    return $jar;
}

function bektos_call(array $params, $jar, $method, $path, $body = null)
{
    list($code, $json, $err) = bektos_request($params, $method, $path, $body, $jar);
    if ($err) {
        return [null, $err];
    }
    if ($code >= 400) {
        return [null, ($json['error'] ?? 'HTTP ' . $code)];
    }
    return [$json, null];
}

function bektos_TestConnection(array $params)
{
    $jar = bektos_login($params);
    if (strpos($jar, 'ERR:') === 0) {
        return ['success' => false, 'error' => substr($jar, 4)];
    }
    list($me, $err) = bektos_call($params, $jar, 'GET', '/me');
    if ($err || ($me['role'] ?? '') !== 'admin') {
        return ['success' => false, 'error' => $err ?: 'the account is not an admin'];
    }
    return ['success' => true];
}

function bektos_CreateAccount(array $params)
{
    $domain = strtolower(trim($params['domain']));
    if ($domain === '') {
        return 'The order has no domain';
    }
    $kind = $params['configoption1'] ?: 'wordpress';
    $jar = bektos_login($params);
    if (strpos($jar, 'ERR:') === 0) {
        return substr($jar, 4);
    }
    list($res, $err) = bektos_call($params, $jar, 'POST', '/sites', ['domain' => $domain, 'kind' => $kind, 'admin_email' => $params['clientsdetails']['email']]);
    if ($err) {
        return 'Site creation failed: ' . $err;
    }
    $siteId = $res['site']['id'];

    list($u, $err) = bektos_call($params, $jar, 'POST', '/users', ['username' => $params['username'], 'password' => $params['password'], 'role' => 'client', 'sites' => [$siteId]]);
    if ($err) {
        return 'The site was created but the customer login was not: ' . $err;
    }
    $pkg = trim((string) $params['configoption2']);
    if ($pkg !== '') {
        list($pk, $err) = bektos_call($params, $jar, 'GET', '/packages');
        $pid = 0;
        foreach (($pk ?: []) as $p) {
            if ($p['name'] === $pkg) {
                $pid = $p['id'];
            }
        }
        if (!$pid) {
            return 'The account was created but the package "' . $pkg . '" does not exist on the panel';
        }
        list($x, $err) = bektos_call($params, $jar, 'PUT', '/users/' . $u['id'] . '/package', ['package_id' => $pid]);
        if ($err) {
            return 'The account was created but the package could not be applied: ' . $err;
        }
    }
    return 'success';
}

function bektos_TerminateAccount(array $params)
{
    $domain = strtolower(trim($params['domain']));
    $jar = bektos_login($params);
    if (strpos($jar, 'ERR:') === 0) {
        return substr($jar, 4);
    }
    list($sl, $err) = bektos_call($params, $jar, 'GET', '/sites');
    if ($err) {
        return $err;
    }
    foreach ($sl as $s) {
        if ($s['domain'] === $domain) {
            list($x, $err) = bektos_call($params, $jar, 'DELETE', '/sites/' . $s['id']);
            if ($err) {
                return 'Site removal failed: ' . $err;
            }
        }
    }
    list($ul, $err) = bektos_call($params, $jar, 'GET', '/users');
    foreach (($ul ?: []) as $u) {
        if ($u['username'] === $params['username'] && $u['role'] === 'client') {
            bektos_call($params, $jar, 'DELETE', '/users/' . $u['id']);
        }
    }
    return 'success';
}

function bektos_SuspendResume(array $params, $action)
{
    $domain = strtolower(trim($params['domain']));
    $jar = bektos_login($params);
    if (strpos($jar, 'ERR:') === 0) {
        return substr($jar, 4);
    }
    list($sl, $err) = bektos_call($params, $jar, 'GET', '/sites');
    if ($err) {
        return $err;
    }
    foreach (($sl ?: []) as $s) {
        if ($s['domain'] === $domain) {
            list($x, $err) = bektos_call($params, $jar, 'POST', '/sites/' . $s['id'] . '/' . $action, new stdClass());
            return $err ? $err : 'success';
        }
    }
    return 'Site not found on the panel: ' . $domain;
}

function bektos_SuspendAccount(array $params)
{
    return bektos_SuspendResume($params, 'suspend');
}

function bektos_UnsuspendAccount(array $params)
{
    return bektos_SuspendResume($params, 'resume');
}
