// The secret stores of an organization: places outside Hotline that keep secrets and
// certificates, such as OpenBao. Each proxy logs in and reads them itself, so here is only
// where they are and how proxies log in. A change goes at once into each proxy config that
// uses one. The list, the page to add one and the page to change one look as those of the
// other things.
import { Fragment, useCallback, useState } from 'react';
import type { JSX } from 'react';
import {
  changeSecretStore,
  createSecretStore,
  deleteSecretStore,
  getSecretStore,
  listProxyConfigs,
  listSecretStores,
  messageOf,
} from './api.ts';
import { Link, go } from './address.tsx';
import { useAction, useAsked } from './asking.ts';
import { usesOfStore } from './certs.ts';
import { Confirm } from './confirm.tsx';
import { Choice, Fold, SettingField, WhereOnMachine, countSet } from './fields.tsx';
import { Field, Note, RowLink, Table, Title } from './parts.tsx';
import type { Place } from './place.ts';
import { Problems } from './proxyconfigform.tsx';
import type { ProxyConfig, SecretStore } from './read.ts';
import { referenceOf, referenceTo, titleOf, valueAt } from './settings.ts';
import type { OnMachine, Values } from './settings.ts';

type Way = 'kubernetes' | 'appRole' | 'jwt' | 'certificate' | 'token';

const ways: readonly { way: Way; name: string; says: string; mount: string }[] = [
  {
    way: 'kubernetes',
    name: 'Kubernetes',
    says: 'Each proxy logs in as its own pod. No secret to hand out.',
    mount: 'kubernetes',
  },
  {
    way: 'appRole',
    name: 'AppRole',
    says: 'A role ID and a secret ID, for machines outside Kubernetes.',
    mount: 'approle',
  },
  {
    way: 'jwt',
    name: 'JWT',
    says: 'A signed identity from a cloud or another issuer that OpenBao trusts.',
    mount: 'jwt',
  },
  {
    way: 'certificate',
    name: 'TLS client certificate',
    says: 'A certificate the proxy already has.',
    mount: 'cert',
  },
  {
    way: 'token',
    name: 'A ready token',
    says: 'Something else, such as OpenBao Agent, keeps it fresh.',
    mount: '',
  },
];

const wayOf = (settings: Values): (typeof ways)[number] | undefined =>
  ways.find(({ way }) => valueAt(settings, ['openbao', 'login', way]) !== undefined);

const addressOf = ({ settings }: SecretStore): string => {
  const address = valueAt(settings, ['openbao', 'address']);
  return typeof address === 'string' ? address : titleOf(address);
};

// StoreUse is a proxy config that uses a store, and for what.
interface StoreUse {
  config: ProxyConfig;
  what: string[];
}

const usesIn = (configs: readonly ProxyConfig[], store: string): StoreUse[] =>
  configs
    .filter(({ secretStores = [] }) => secretStores.some(({ id }) => id === store))
    .map((config) => ({ config, what: usesOfStore(config, store) }));

export function SecretStores({ place }: { place: Place }): JSX.Element {
  const organization = place.organization.id;
  const { answer: stores, error } = useAsked(
    useCallback(() => listSecretStores(organization), [organization]),
    30,
  );
  const { answer: configs = [] } = useAsked(
    useCallback(() => listProxyConfigs(organization), [organization]),
    30,
  );
  return (
    <>
      <div className="head">
        <Title>Secret stores</Title>
        {place.isAdmin && (
          <Link to={place.of('secret-stores/add')} className="button go">
            Add a secret store
          </Link>
        )}
      </div>
      <p className="soft">
        Places outside Hotline that keep secrets and certificates, such as OpenBao. Each proxy logs in and reads them
        itself: Hotline keeps only where they are, never a secret. Any{' '}
        <Link to={place.of('proxy-configs')}>proxy config</Link> can use them. Hotline cannot see whether a store is up:
        a proxy that cannot load its config because of one says so on <Link to={place.of('proxies')}>its own page</Link>
        .
      </p>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {stores !== undefined && (
        <Table of="stores" names={{ Name: '', Address: 'below', 'Proxies log in with': 'below', 'Used by': 'below' }}>
          {stores.map((store) => (
            <StoreRow key={store.id} place={place} store={store} uses={usesIn(configs, store.id)} />
          ))}
          {stores.length === 0 && (
            <li className="none">
              No secret stores yet. Without one, secrets come from files and variables on each proxy&apos;s machine.
            </li>
          )}
        </Table>
      )}
    </>
  );
}

// StoreRow is one line of the list. For an admin it leads to the page that changes it.
function StoreRow({ place, store, uses }: { place: Place; store: SecretStore; uses: StoreUse[] }): JSX.Element {
  return (
    <li>
      <RowLink to={place.isAdmin ? place.of(`secret-stores/${store.id}`) : undefined}>
        <b>{store.name}</b>
        <span className="below value" data-name="Address">
          {addressOf(store)}
        </span>
        <span className="below" data-name="Proxies log in with">
          {wayOf(store.settings)?.name}
        </span>
        <span className="below" data-name="Used by">
          {uses.length === 0 ? (
            <span className="soft">Nothing yet</span>
          ) : (
            uses.map(({ config, what }) => `${config.name}: ${what.join(', ')}`).join('; ')
          )}
        </span>
      </RowLink>
    </li>
  );
}

export function AddSecretStore({ place }: { place: Place }): JSX.Element {
  const back = place.of('secret-stores');
  return (
    <>
      <div className="head">
        <Title>Add a secret store</Title>
        <Link to={back} className="button flat">
          Close
        </Link>
      </div>
      <div className="card">
        <StoreForm
          back={back}
          save={async (name, settings) => {
            await createSecretStore(place.organization.id, { name, settings });
            go(back);
          }}
        />
      </div>
    </>
  );
}

export function ChangeSecretStore({ place, id }: { place: Place; id: string }): JSX.Element {
  const organization = place.organization.id;
  const { answer: store, error } = useAsked(
    useCallback(() => getSecretStore(organization, id), [organization, id]),
    3600,
  );
  return (
    <>
      <div className="head">
        <Title>{store === undefined ? 'Secret store' : `Change ${store.name}`}</Title>
        <Link to={place.of('secret-stores')} className="button flat">
          Close
        </Link>
      </div>
      {error !== undefined && <Note kind="failed">{messageOf(error)}</Note>}
      {store !== undefined && <OpenedStore place={place} store={store} />}
    </>
  );
}

// OpenedStore keeps the version the page opened on, however often the page asks again, so
// that a newer one saved meanwhile refuses the save.
function OpenedStore({ place, store }: { place: Place; store: SecretStore }): JSX.Element {
  const organization = place.organization.id;
  const [version] = useState(store.version);
  const { answer: configs } = useAsked(
    useCallback(() => listProxyConfigs(organization), [organization]),
    30,
  );
  const back = place.of('secret-stores');
  const uses = usesIn(configs ?? [], store.id);
  const links = uses.map(({ config, what }, at) => (
    <Fragment key={config.id}>
      {at > 0 && '; '}
      <Link to={place.of(`proxy-configs/${config.id}`)}>{config.name}</Link>
      {`: ${what.join(', ')}`}
    </Fragment>
  ));
  return (
    <>
      <div className="card">
        {uses.length > 0 && (
          <Note kind="info">
            <p>A change goes at once to the proxies of the proxy configs that use it. {links}.</p>
          </Note>
        )}
        <StoreForm
          store={store}
          back={back}
          save={async (name, settings) => {
            await changeSecretStore(organization, store.id, { name, settings, version });
            go(back);
          }}
        />
      </div>
      {uses.length > 0 ? (
        <p className="soft">Cannot go while it is used. Point these elsewhere first. {links}.</p>
      ) : (
        configs !== undefined && (
          <Confirm
            label="Remove"
            about={store.name}
            question={`Remove “${store.name}”?`}
            yes="Remove the secret store"
            run={async () => {
              await deleteSecretStore(organization, store.id);
              go(back);
            }}
          >
            Only Hotline forgets it. Nothing in the store itself changes.
          </Confirm>
        )
      )}
    </>
  );
}

const at = (settings: Values, ...path: string[]): unknown => valueAt(settings, ['openbao', ...path]);

const machineAt = (settings: Values, ...path: string[]): OnMachine => {
  const reference = referenceOf(valueAt(settings, ['openbao', 'login', ...path]));
  return reference === undefined || reference.from === 'secretStore' ? { from: 'file', where: '' } : reference;
};

// Login is what each way to log in takes. What is filled in for one way stays when
// another is picked, until it is saved.
interface Login {
  // role, roleId and mount are as the settings hold them, perhaps read on the proxy's machine.
  role: unknown;
  roleId: unknown;
  mount: unknown;
  secretId: OnMachine;
  jwt: OnMachine;
  cert: OnMachine;
  key: OnMachine;
  token: OnMachine;
}

const loginIn = (settings: Values, way: Way): Login => ({
  role: at(settings, 'login', way, 'role'),
  roleId: at(settings, 'login', 'appRole', 'roleId'),
  mount: at(settings, 'login', way, 'mount'),
  secretId: machineAt(settings, 'appRole', 'secretId'),
  jwt: machineAt(settings, 'jwt', 'token'),
  cert: machineAt(settings, 'certificate', 'cert'),
  key: machineAt(settings, 'certificate', 'key'),
  token: machineAt(settings, 'token'),
});

const trimmed = ({ from, where }: OnMachine): Values => referenceTo({ from, where: where.trim() });
const given = (value: unknown): unknown => (typeof value === 'string' ? value.trim() : value);
const ifAny = (name: string, value: unknown): Values =>
  value === undefined || given(value) === '' ? {} : { [name]: given(value) };

function loginSettings(way: Way, login: Login): Values {
  const role = { role: given(login.role) };
  const mount = ifAny('mount', login.mount);
  switch (way) {
    case 'kubernetes':
      return { kubernetes: { ...role, ...mount } };
    case 'appRole':
      return { appRole: { roleId: given(login.roleId), secretId: trimmed(login.secretId), ...mount } };
    case 'jwt':
      return { jwt: { ...role, token: trimmed(login.jwt), ...mount } };
    case 'certificate':
      return { certificate: { ...role, cert: trimmed(login.cert), key: trimmed(login.key), ...mount } };
    case 'token':
  }
  return { token: trimmed(login.token) };
}

interface StoreFormProps {
  store?: SecretStore;
  save: (name: string, settings: Values) => Promise<void>;
  back: string;
}

// StoreForm is where a secret store is, and how each proxy logs in to it.
function StoreForm({ store, save, back }: StoreFormProps): JSX.Element {
  const before = store?.settings ?? {};
  const [name, setName] = useState(store?.name ?? '');
  const [address, setAddress] = useState(at(before, 'address'));
  const [namespace, setNamespace] = useState(at(before, 'namespace'));
  const [caCert, setCACert] = useState(at(before, 'caCert'));
  const [way, setWay] = useState<Way>(wayOf(before)?.way ?? 'kubernetes');
  const [login, setLogin] = useState(() => loginIn(before, way));
  const { busy, error, run } = useAction();
  const set = (part: Partial<Login>): void => {
    setLogin({ ...login, ...part });
  };
  const usualMount = ways.find((each) => each.way === way)?.mount ?? '';
  return (
    <form
      aria-label="Secret store"
      onSubmit={(event) => {
        event.preventDefault();
        const openbao = {
          address: given(address),
          ...ifAny('namespace', namespace),
          ...ifAny('caCert', caCert),
          login: loginSettings(way, login),
        };
        run(() => save(name.trim(), { openbao }));
      }}
    >
      {error !== undefined && <Problems error={error} />}
      <div className="fields">
        <Field
          label="Name"
          hint="Only for people, such as main."
          value={name}
          maxLength={100}
          required
          onChange={(event) => {
            setName(event.target.value);
          }}
        />
        {/* OpenBao is the only kind so far: the choice says that there can be others. */}
        <Choice
          label="Kind"
          hint="More kinds can come later."
          value="openbao"
          options={[{ value: 'openbao', label: 'OpenBao' }]}
          change={() => undefined}
        />
      </div>
      <SettingField
        label="Address"
        hint="Where proxies reach it, for the whole cluster. Hotline itself never connects to it."
        expects="The store's address."
        kind={{ is: 'text', example: 'https://bao.acme.example:8200' }}
        value={address}
        required
        change={setAddress}
      />
      <fieldset>
        <legend>How do proxies log in?</legend>
        {ways.map((each) => (
          <label key={each.way} className="choice">
            <input
              type="radio"
              name="way"
              checked={way === each.way}
              onChange={() => {
                setWay(each.way);
                // Each way has a path of its own, and the usual one unless somebody says so.
                set({ mount: undefined });
              }}
            />
            <span>
              {each.name}
              <small className="soft">{each.says}</small>
            </span>
          </label>
        ))}
      </fieldset>
      <div className="fields">
        {way === 'appRole' && (
          <SettingField
            label="Role ID"
            hint="Like a user name, not a secret. Your OpenBao admin has it."
            expects="The role ID."
            kind={{ is: 'text' }}
            value={login.roleId}
            required
            change={(roleId) => {
              set({ roleId });
            }}
          />
        )}
        {(way === 'kubernetes' || way === 'jwt' || way === 'certificate') && (
          <SettingField
            label="Role"
            hint="Your OpenBao admin has it."
            expects="The role."
            kind={{ is: 'text', example: 'hotline-proxy' }}
            value={login.role}
            required
            change={(role) => {
              set({ role });
            }}
          />
        )}
        {way === 'appRole' && (
          <MachineField
            label="Secret ID"
            value={login.secretId}
            change={(secretId) => {
              set({ secretId });
            }}
          />
        )}
        {way === 'jwt' && (
          <MachineField
            label="The JWT"
            value={login.jwt}
            change={(jwt) => {
              set({ jwt });
            }}
          />
        )}
        {way === 'certificate' && (
          <>
            <MachineField
              label="Certificate"
              value={login.cert}
              change={(cert) => {
                set({ cert });
              }}
            />
            <MachineField
              label="Its key"
              value={login.key}
              change={(key) => {
                set({ key });
              }}
            />
          </>
        )}
        {way === 'token' && (
          <MachineField
            label="Token"
            value={login.token}
            change={(token) => {
              set({ token });
            }}
          />
        )}
      </div>
      <Fold set={countSet(namespace, caCert, way === 'token' ? undefined : login.mount)}>
        <SettingField
          label="Namespace"
          hint="Only when your OpenBao has namespaces."
          expects="The namespace."
          kind={{ is: 'text' }}
          value={namespace}
          change={setNamespace}
        />
        <SettingField
          label="Certificate authority file"
          hint="To trust the store's own certificate. On the proxy's machine."
          expects="The path of the file."
          kind={{ is: 'text', example: '/etc/hotline/bao-ca.pem' }}
          value={caCert}
          change={setCACert}
        />
        {way !== 'token' && (
          <SettingField
            label="Login path"
            hint="When it is not the usual one."
            expects="The path."
            kind={{ is: 'text', example: usualMount }}
            value={login.mount}
            change={(mount) => {
              set({ mount });
            }}
          />
        )}
      </Fold>
      <div className="acts end">
        <Link to={back} className="button flat">
          Cancel
        </Link>
        <button type="submit" className="go" disabled={busy}>
          Save
        </button>
      </div>
    </form>
  );
}

// MachineField is a secret that each proxy reads on its own machine, to log in with.
function MachineField({
  label,
  value,
  change,
}: {
  label: string;
  value: OnMachine;
  change: (value: OnMachine) => void;
}): JSX.Element {
  return (
    <div className="field">
      <span>{label}</span>
      <select
        aria-label={`${label}: where it is`}
        value={value.from}
        onChange={(event) => {
          change({ ...value, from: event.target.value === 'env' ? 'env' : 'file' });
        }}
      >
        <option value="file">Read from a file</option>
        <option value="env">Read from a variable</option>
      </select>
      <WhereOnMachine label={label} reference={value} change={change} />
      <small className="soft">On the proxy&apos;s machine.</small>
    </div>
  );
}
