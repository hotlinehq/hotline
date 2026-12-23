// The proxy configs of an organization.
import { useCallback } from 'react';
import type { JSX } from 'react';
import { listProxies, listProxyConfigs, messageOf } from './api.ts';
import { Link } from './address.tsx';
import { useAsked } from './asking.ts';
import { Note, Table, TagList, Title } from './parts.tsx';
import type { Place } from './place.ts';
import type { Proxy, ProxyConfig } from './read.ts';

export function ProxyConfigs({ place }: { place: Place }): JSX.Element {
  const organization = place.organization.id;
  const { answer: configs, error } = useAsked(
    useCallback(() => listProxyConfigs(organization), [organization]),
    5,
  );
  const { answer: proxies } = useAsked(
    useCallback(() => listProxies(organization), [organization]),
    5,
  );
  return (
    <>
      <div className="head">
        <Title>Proxy configs</Title>
        {place.isAdmin && (
          <Link to={place.of('proxy-configs/add')} className="button go">
            Add a proxy config
          </Link>
        )}
      </div>
      <p className="soft">
        A proxy config says where apps reach a proxy and where its records go. Each proxy gets the one that fits its
        tags, together with the apis of its integrations.
      </p>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {configs !== undefined && (
        <Table of="configs" names={{ Name: '', 'For proxies with': 'below', Version: '', Proxies: '' }}>
          {configs.map((config) => (
            <li key={config.id}>
              <Link to={place.of(`proxy-configs/${config.id}`)} className="row">
                <b>{config.name}</b>
                <span className="below">
                  <TagList tags={config.tags} none="Any tags" />
                </span>
                <span>{config.version}</span>
                <span>{proxies !== undefined && <Tally config={config} proxies={proxies} />}</span>
              </Link>
            </li>
          ))}
          {configs.length === 0 && <li className="none">No proxy configs yet. Proxies are idle until there is one.</li>}
        </Table>
      )}
    </>
  );
}

function Tally({ config, proxies }: { config: ProxyConfig; proxies: Proxy[] }): JSX.Element {
  const its = proxies.filter(({ connected, proxyConfigId }) => connected && proxyConfigId === config.id);
  const failed = its.filter(({ state }) => state === 'failed').length;
  const running = its.filter(
    ({ state, proxyConfigVersion }) => state === 'applied' && proxyConfigVersion === config.version,
  ).length;
  return (
    <>
      {`${running.toLocaleString()} of ${its.length.toLocaleString()} run it`}
      {failed > 0 && <span className="wrong">{`, ${failed.toLocaleString()} failed`}</span>}
    </>
  );
}
