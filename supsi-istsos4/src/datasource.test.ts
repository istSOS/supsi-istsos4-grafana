import { DataSourceInstanceSettings, dataFrameToJSON, toDataFrame } from '@grafana/data';
import {
  BackendSrv,
  FetchResponse,
  TemplateSrv,
  config,
  getTemplateSrv,
  setBackendSrv,
  setTemplateSrv,
} from '@grafana/runtime';
import { Subject, of, throwError } from 'rxjs';

import { DataSource } from './datasource';
import { IstSOS4Query, MyDataSourceOptions } from './types';
import { buildODataQuery } from './queryBuilder';

const query: IstSOS4Query = { refId: 'VariableQuery', entity: 'Datastreams' };
const settings = {
  id: 1,
  uid: 'istsos4',
  type: 'supsi-istsos4-datasource',
  jsonData: {},
} as DataSourceInstanceSettings<MyDataSourceOptions>;

function variableResponse(texts = ['Temperature'], values = ['42']) {
  return {
    status: 200,
    data: {
      results: {
        VariableQuery: {
          frames: [
            dataFrameToJSON(
              toDataFrame({
                fields: [
                  { name: 'text', values: texts },
                  { name: 'value', values },
                ],
              })
            ),
          ],
        },
      },
    },
  } as FetchResponse;
}

describe('dashboard variable loading', () => {
  const fetch = jest.fn();
  let datasource: DataSource;

  beforeEach(() => {
    fetch.mockReset();
    config.featureToggles = {};
    setBackendSrv({ fetch } as unknown as BackendSrv);
    datasource = new DataSource(settings);
  });

  afterEach(() => jest.restoreAllMocks());

  it('returns variable labels and IDs', async () => {
    fetch.mockReturnValue(of(variableResponse()));
    await expect(datasource.metricFindQuery(query)).resolves.toEqual([{ text: 'Temperature', value: '42' }]);
  });

  it('allows a successful query with no matching entities', async () => {
    fetch.mockReturnValue(of(variableResponse([], [])));
    await expect(datasource.metricFindQuery(query)).resolves.toEqual([]);
  });

  it('reports backend query errors instead of returning an empty dropdown', async () => {
    fetch.mockReturnValue(
      of({
        status: 200,
        data: { results: { VariableQuery: { error: 'SensorThings API returned HTTP 503', status: 500 } } },
      })
    );
    await expect(datasource.metricFindQuery(query)).rejects.toThrow('SensorThings API returned HTTP 503');
  });

  it('reports failed HTTP requests instead of returning an empty dropdown', async () => {
    fetch.mockReturnValue(throwError(() => ({ status: 504, statusText: 'Gateway Timeout' })));
    await expect(datasource.metricFindQuery(query)).rejects.toThrow('Gateway Timeout');
  });

  it('keeps simultaneous variable requests alive, including across datasource instances', async () => {
    jest.spyOn(Date, 'now').mockReturnValue(123456789);
    const pending = new Map<string, Subject<FetchResponse>>();
    fetch.mockImplementation(({ requestId }: { requestId: string }) => {
      // Grafana cancels an in-flight request when a new one uses the same requestId.
      pending.get(requestId)?.error({ status: -1, statusText: 'Request was aborted', cancelled: true });
      const response = new Subject<FetchResponse>();
      pending.set(requestId, response);
      return response;
    });

    const requests = Promise.all([
      datasource.metricFindQuery(query),
      datasource.metricFindQuery(query),
      new DataSource(settings).metricFindQuery(query),
    ]);
    for (const response of pending.values()) {
      response.next(variableResponse());
      response.complete();
    }

    await expect(requests).resolves.toEqual([
      [{ text: 'Temperature', value: '42' }],
      [{ text: 'Temperature', value: '42' }],
      [{ text: 'Temperature', value: '42' }],
    ]);
  });
});

describe('custom expression variable substitution', () => {
  it('leaves plain literals and $expand options untouched', () => {
    const datasource = new DataSource(settings);
    const expression =
      "$filter=startswith(name,'TIC') and (name eq 'TIC_BELL')&$expand=Locations($select=location),Datastreams($top=1;$filter=Network/name eq '12RA4CABOSCH';$select=name)";

    expect((datasource as any).applyCustomVariableSubstitution(expression, {})).toBe(expression);
  });
});

describe('membership variable substitution', () => {
  const replace = jest.fn();
  const originalTemplateSrv = getTemplateSrv();
  beforeEach(() => {
    replace.mockReset();
    setTemplateSrv({ replace } as unknown as TemplateSrv);
  });
  afterEach(() => setTemplateSrv(originalTemplateSrv));

  const membershipQuery = (value: unknown): IstSOS4Query => ({
    refId: 'A',
    entity: 'Things',
    filters: [{ id: 'a', type: 'basic', field: 'id', operator: 'in', value: value as object, negated: true }],
  });

  it('expands a multivalue variable alongside literals and preserves negation', () => {
    replace.mockReturnValue('["2","3"]');
    const original = membershipQuery([1, '${things}']);
    const substituted = new DataSource(settings).applyTemplateVariables(original, {});
    expect(substituted.filters![0].value).toEqual([1, '2', '3']);
    expect(buildODataQuery(substituted, false)).toBe('?$filter=not (id in (1,2,3))');
    expect(original.filters![0].value).toEqual([1, '${things}']);
    expect(replace).toHaveBeenCalledWith('${things}', {}, 'json');
  });

  it('keeps commas and apostrophes inside variable string values', () => {
    replace.mockReturnValue('["A,B","O\'Brien"]');
    const original = membershipQuery(['$names']);
    original.filters![0].field = 'name';
    const substituted = new DataSource(settings).applyTemplateVariables(original, {});
    expect(buildODataQuery(substituted, false)).toBe("?$filter=not (name in ('A,B','O''Brien'))");
  });

  it('keeps a single variable string containing a comma as one value', () => {
    replace.mockReturnValue('"A,B"');
    const substituted = new DataSource(settings).applyTemplateVariables(membershipQuery(['$name']), {});
    expect(substituted.filters![0].value).toEqual(['A,B']);
  });

  it.each([[], '', null, {}, [''], [1, null]])('rejects invalid membership input %j', (value) => {
    expect(() => new DataSource(settings).applyTemplateVariables(membershipQuery(value), {})).toThrow(
      'In filters require at least one non-empty value.'
    );
  });

  it.each(['[]', '""', '$things'])('rejects empty or unresolved variable output %s', (output) => {
    replace.mockReturnValue(output);
    expect(() => new DataSource(settings).applyTemplateVariables(membershipQuery(['$things']), {})).toThrow(
      'must resolve to one or more values for In'
    );
  });
});
