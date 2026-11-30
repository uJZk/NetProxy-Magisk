import { createApp } from "vue";
import App from "./App.vue";
import { provideA2UI, DEFAULT_CATALOG, defaultTheme } from "a2ui-vue";
import "a2ui-vue/dist/a2ui-vue.css";
const app = createApp(App);
provideA2UI({ app, catalog: DEFAULT_CATALOG, theme: defaultTheme });
app.mount("#app");
