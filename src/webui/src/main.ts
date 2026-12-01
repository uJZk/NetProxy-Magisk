import { createApp } from "vue";
import App from "./App.vue";
import { provideA2UI, DEFAULT_CATALOG, defaultTheme } from "a2ui-vue";
import { createVuetify } from "vuetify";
import { md3 } from "vuetify/blueprints";
import { aliases, mdi } from "vuetify/iconsets/mdi-svg";
import "a2ui-vue/dist/a2ui-vue.css";
import "vuetify/styles";

const app = createApp(App);
app.use(createVuetify({
  blueprint: md3,
  icons: { defaultSet: "mdi", aliases, sets: { mdi } },
  theme: {
    defaultTheme: "system",
    themes: {
      light: { dark: false, colors: { primary: "#5c50a2", secondary: "#625b71", background: "#faf8ff", surface: "#fffbff", error: "#ba1a1a" } },
      dark: { dark: true, colors: { primary: "#cbc2ff", secondary: "#cbc3dc", background: "#141218", surface: "#1d1b20", error: "#ffb4ab" } },
    },
  },
}));
provideA2UI({
  app,
  catalog: {
    ...DEFAULT_CATALOG,
    Text: () => import("./material/Text.vue"),
    Button: () => import("./material/Button.vue"),
    CheckBox: () => import("./material/CheckBox.vue"),
    TextField: () => import("./material/TextField.vue"),
    ChoicePicker: () => import("./material/ChoicePicker.vue"),
  },
  theme: defaultTheme,
});
app.mount("#app");
