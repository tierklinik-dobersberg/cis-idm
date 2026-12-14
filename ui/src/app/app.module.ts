import { registerLocaleData } from '@angular/common';
import localeDeAt from '@angular/common/locales/de-AT';
import { APP_INITIALIZER, LOCALE_ID, NgModule, isDevMode } from '@angular/core';
import { BrowserModule } from '@angular/platform-browser';
import { BrowserAnimationsModule } from '@angular/platform-browser/animations';
import { OverlayModule } from '@angular/cdk/overlay';
import { AppRoutingModule } from './app-routing.module';
import { AppComponent } from './app.component';
import {
  AUTH_SERVICE,
  NOTIFY_SERVICE,
  SELF_SERVICE,
  TRANSPORT,
  USER_SERVICE,
  authServiceFactory,
  notifyServiceFactory,
  selfServiceFactory,
  transportFactory,
  userServiceFactory,
} from './clients';

import { HttpClient, HttpClientModule } from '@angular/common/http';
import { ActivatedRoute, Router } from '@angular/router';
import { map } from 'rxjs';
import { ConfigService, RemoteConfig } from './config.service';
import { ServiceWorkerModule } from '@angular/service-worker';
import { NavigationComponent } from './navigation';
import { TkdLayoutModule } from '@tierklinik-dobersberg/angular/layout';
import { TkdButtonDirective } from './components/button';
import { TkdImageComponent } from './components/image';
import { TkdAvatarComponent } from './components/avatar';
import { TkdMenuModule } from './components/menu';
import { TkdSideNavComponent } from './components/navigation';
import { provideL10nIntl, provideL10nTranslation } from 'angular-l10n';
import { TranslationLoader, l10nConfig } from './l10n-config';

const loadConfigFactory = (client: HttpClient) => {
  return () =>
    client.get<RemoteConfig>(`/config.json`).pipe(
      map((response) => {
        ConfigService.Config = response;
        console.log('remote configuration loaded', response);
      })
    );
};

// Locale data for Angular's pipes (date, number, ...). Must match the
// language configured for angular-l10n in l10n-config.ts.
registerLocaleData(localeDeAt);

@NgModule({
  declarations: [AppComponent, NavigationComponent],
  imports: [
    BrowserModule,
    HttpClientModule,
    AppRoutingModule,
    TkdLayoutModule,
    TkdButtonDirective,
    TkdImageComponent,
    TkdAvatarComponent,
    TkdMenuModule,
    TkdSideNavComponent,
    BrowserAnimationsModule,
    OverlayModule,
    ServiceWorkerModule.register('ngsw-worker.js', {
      enabled: !isDevMode(),
      // Register the ServiceWorker as soon as the application is stable
      // or after 30 seconds (whichever comes first).
      registrationStrategy: 'registerWhenStable:30000',
    }),
  ],
  providers: [
    { provide: LOCALE_ID, useValue: 'de-AT' },
    {
      provide: APP_INITIALIZER,
      multi: true,
      useFactory: loadConfigFactory,
      deps: [HttpClient],
    },
    {
      provide: TRANSPORT,
      useFactory: transportFactory,
      deps: [ActivatedRoute, Router],
    },
    {
      provide: AUTH_SERVICE,
      useFactory: authServiceFactory,
      deps: [TRANSPORT],
    },
    {
      provide: SELF_SERVICE,
      useFactory: selfServiceFactory,
      deps: [TRANSPORT],
    },
    {
      provide: NOTIFY_SERVICE,
      useFactory: notifyServiceFactory,
      deps: [TRANSPORT],
    },
    {
      provide: USER_SERVICE,
      useFactory: userServiceFactory,
      deps: [TRANSPORT]
    },
    provideL10nTranslation(
      l10nConfig,
      {
        translationLoader: TranslationLoader
      }
    ),
    provideL10nIntl(),
  ],
  bootstrap: [AppComponent],
})
export class AppModule {}
