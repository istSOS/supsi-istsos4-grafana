import {
  CoreApp,
  DataQueryRequest,
  DataSourceInstanceSettings,
  dateTime,
  LoadingState,
  MetricFindValue,
  ScopedVars,
} from '@grafana/data';
import { DataSourceWithBackend, getTemplateSrv } from '@grafana/runtime';
import { firstValueFrom } from 'rxjs';
import { v4 as uuidv4 } from 'uuid';

import { compareEntityNames } from './utils/utils';
import { DEFAULT_QUERY, IstSOS4Query, MyDataSourceOptions } from './types';
import { membershipValues, MembershipValue } from './utils/filterValues';

export class DataSource extends DataSourceWithBackend<IstSOS4Query, MyDataSourceOptions> {
  constructor(instanceSettings: DataSourceInstanceSettings<MyDataSourceOptions>) {
    super(instanceSettings);
  }

  getDefaultQuery(_: CoreApp): Partial<IstSOS4Query> {
    return DEFAULT_QUERY;
  }

  filterQuery(query: IstSOS4Query): boolean {
    return Boolean(query.entity) && !query.hide;
  }

  applyTemplateVariables(query: IstSOS4Query, scopedVars: ScopedVars): IstSOS4Query {
    const modifiedQuery: IstSOS4Query = {
      ...query,
      alias: query.alias ? getTemplateSrv().replace(query.alias, scopedVars) : query.alias,
      entityId: this.applyEntityIdVariableSubstitution(query.entityId, scopedVars),
      navigationPath: query.navigationPath?.map((segment) => ({
        ...segment,
        entityId: this.applyEntityIdVariableSubstitution(segment.entityId, scopedVars),
      })),
    };

    if (modifiedQuery.expression) {
      modifiedQuery.expression = this.applyCustomVariableSubstitution(modifiedQuery.expression, scopedVars);
    }

    if (modifiedQuery.filters) {
      modifiedQuery.filters = modifiedQuery.filters
        .map((filter) => {
          const filterWithVariables = {
            ...filter,
            value:
              filter.operator === 'in' && !modifiedQuery.expression?.trim()
                ? this.applyMembershipVariableSubstitution(filter.value, scopedVars)
                : this.applyFilterValueVariableSubstitution(filter.value, scopedVars),
          } as typeof filter & { startDate?: string; endDate?: string };

          if (filterWithVariables.startDate) {
            filterWithVariables.startDate = this.applyFilterValueVariableSubstitution(
              filterWithVariables.startDate,
              scopedVars
            );
          }
          if (filterWithVariables.endDate) {
            filterWithVariables.endDate = this.applyFilterValueVariableSubstitution(
              filterWithVariables.endDate,
              scopedVars
            );
          }

          if (filter.type !== 'variable') {
            return filterWithVariables;
          }

          const variableFilter = filterWithVariables as typeof filterWithVariables & {
            variableName: string;
            entity: IstSOS4Query['entity'];
          };
          const variableValue = getTemplateSrv().replace(variableFilter.variableName, scopedVars);
          if (!variableValue || variableValue === variableFilter.variableName) {
            return { ...variableFilter, value: null };
          }

          if (compareEntityNames(variableFilter.entity, query.entity)) {
            if (!/^\d+$/.test(variableValue)) {
              throw new Error(`Variable ${variableFilter.variableName} must resolve to a single numeric entity ID.`);
            }
            modifiedQuery.entityId = Number(variableValue);
            return null;
          }
          return { ...variableFilter, value: variableValue };
        })
        .filter((filter): filter is NonNullable<typeof filter> => filter !== null);
    }

    return modifiedQuery;
  }

  async metricFindQuery(
    query: IstSOS4Query,
    options?: { scopedVars?: ScopedVars; range?: DataQueryRequest['range'] }
  ): Promise<MetricFindValue[]> {
    const scopedVars = options?.scopedVars ?? {};
    const target: IstSOS4Query = {
      ...this.applyTemplateVariables(query, scopedVars),
      refId: query.refId || 'VariableQuery',
      queryType: 'variable',
    };
    const now = dateTime();
    const range = options?.range ?? {
      from: dateTime(now).subtract(1, 'hour'),
      to: now,
      raw: { from: 'now-1h', to: 'now' },
    };
    const request: DataQueryRequest<IstSOS4Query> = {
      // Grafana cancels in-flight requests that share a request ID.
      requestId: `istsos4-variable-${uuidv4()}`,
      interval: '1s',
      intervalMs: 1000,
      range,
      rangeRaw: range.raw,
      scopedVars,
      targets: [target],
      timezone: 'browser',
      app: CoreApp.Dashboard,
      startTime: Date.now(),
    };

    const response = await firstValueFrom(super.query(request));
    // Grafana's HTTP failure path can still populate only the legacy error field.
    // eslint-disable-next-line @typescript-eslint/no-deprecated
    const error = response.errors?.[0] ?? response.error;
    if (error || response.state === LoadingState.Error) {
      throw new Error(error?.message || 'Failed to load istSOS4 variable values.');
    }
    const frame = response.data[0];
    if (!frame) {
      return [];
    }
    const textField = frame.fields.find((field: { name: string }) => field.name === 'text');
    const valueField = frame.fields.find((field: { name: string }) => field.name === 'value');
    if (!textField || !valueField) {
      return [];
    }
    return textField.values.map((text: unknown, index: number) => ({
      text: String(text ?? ''),
      value: String(valueField.values[index] ?? ''),
    }));
  }

  private applyCustomVariableSubstitution(expression: string, scopedVars: ScopedVars): string {
    const expandedComparisons = expression.replace(
      /([A-Za-z_][A-Za-z0-9_/@.]*)\s+(eq|ne)\s+'([^']*\$[^']*)'/g,
      (match, field, operator, quotedContent) => {
        const substituted = getTemplateSrv().replace(quotedContent, scopedVars, 'csv');
        if (!substituted.includes(',')) {
          return `${field} ${operator} ${this.formatCustomExpressionValue(field, substituted)}`;
        }
        const values = substituted
          .split(',')
          .map((value) => value.trim())
          .filter(Boolean);
        if (values.length === 0) {
          return match;
        }
        const joinOperator = operator === 'eq' ? ' or ' : ' and ';
        return `(${values
          .map((value) => `${field} ${operator} ${this.formatCustomExpressionValue(field, value)}`)
          .join(joinOperator)})`;
      }
    );

    const quotedVariables = expandedComparisons.replace(/'([^']*)'/g, (match, quotedContent) => {
      if (!quotedContent.includes('$')) {
        return match;
      }
      const substituted = getTemplateSrv().replace(quotedContent, scopedVars);
      return `'${substituted
        .split(',')
        .map((value) => value.trim())
        .join("','")}'`;
    });

    return quotedVariables.replace(/\$\{[^}]+\}|\$[A-Za-z_][A-Za-z0-9_]*/g, (match) => {
      return this.isODataQueryOption(match) ? match : getTemplateSrv().replace(match, scopedVars, 'csv');
    });
  }

  private applyEntityIdVariableSubstitution(entityId: number | string | undefined, scopedVars: ScopedVars) {
    if (entityId === undefined || typeof entityId === 'number') {
      return entityId;
    }
    const replacedEntityId = getTemplateSrv().replace(entityId, scopedVars).trim();
    if (!replacedEntityId) {
      return undefined;
    }
    if (!/^\d+$/.test(replacedEntityId)) {
      throw new Error(`Entity ID variable "${entityId}" must resolve to a single numeric ID.`);
    }
    return Number(replacedEntityId);
  }

  private applyMembershipVariableSubstitution(value: unknown, scopedVars: ScopedVars): MembershipValue[] {
    const values = membershipValues(value);
    if (!values.length) {
      throw new Error('In filters require at least one non-empty value.');
    }
    return values.flatMap((item) => {
      if (typeof item !== 'string' || !item.includes('$')) {
        return [item];
      }
      const substituted = getTemplateSrv().replace(item, scopedVars, 'json');
      let resolved: unknown = substituted;
      try {
        resolved = JSON.parse(substituted);
      } catch {
        // Explicit variable formats such as :csv can return a plain list.
      }
      // JSON strings are one literal, even if the string contains a comma.
      const expanded = membershipValues(
        typeof resolved === 'string' && resolved !== substituted ? [resolved] : resolved
      );
      if (!expanded.length || substituted === item) {
        throw new Error(`Variable ${item} must resolve to one or more values for In.`);
      }
      return expanded;
    });
  }

  private applyFilterValueVariableSubstitution(value: unknown, scopedVars: ScopedVars): any {
    if (typeof value !== 'string' || !value.includes('$')) {
      return value;
    }
    return getTemplateSrv().replace(value, scopedVars, 'csv').trim();
  }

  private formatCustomExpressionValue(field: string, value: string): string {
    const trimmed = value.trim();
    if (field.endsWith('@iot.id') || field.endsWith('/id') || field === '@iot.id' || field === 'id') {
      return trimmed;
    }
    if (/^-?\d+(\.\d+)?$/.test(trimmed) || trimmed === 'true' || trimmed === 'false') {
      return trimmed;
    }
    return `'${trimmed}'`;
  }

  private isODataQueryOption(value: string): boolean {
    return [
      '$apply',
      '$batch',
      '$compute',
      '$count',
      '$expand',
      '$filter',
      '$format',
      '$it',
      '$metadata',
      '$orderby',
      '$resultFormat',
      '$root',
      '$search',
      '$select',
      '$skip',
      '$skiptoken',
      '$top',
    ].includes(value);
  }
}
