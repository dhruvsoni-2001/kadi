package code

import (
	"slices"
	"testing"

	"github.com/dhruvsoni-2001/kadi/internal/store"
)

var springProject = map[string]string{
	"src/main/java/com/shop/web/OrderController.java": `package com.shop.web;

import com.shop.service.OrderService;
import com.shop.model.*;
import org.springframework.web.bind.annotation.*;

/** The order endpoints. */
@RestController
@RequestMapping("/api/orders")
public class OrderController {
  private final OrderService service;

  public OrderController(OrderService service) { this.service = service; }

  // Finds one order.
  @GetMapping("/{id}")
  public Order one(@PathVariable long id) {
    Order o = service.find(id);
    for (Item i : o.getItems()) {
      i.check();
    }
    return o;
  }

  @RequestMapping(value = "/{id}/cancel", method = RequestMethod.POST)
  public void cancel(@PathVariable long id) {
    var o = service.find(id);
    switch (o.getState()) {
      case OPEN -> service.cancel(o);
      default -> log("not open");
    }
    service.all().forEach(x -> x.check());
    service.all().stream().map(Order::total);
  }

  private void log(String text) {}
}
`,
	"src/main/java/com/shop/service/OrderService.java": `package com.shop.service;

import com.shop.model.Order;
import com.shop.store.OrderRepository;
import java.util.List;

public class OrderService {
  private final OrderRepository repository = new OrderRepository();

  public Order find(long id) { return repository.load(id); }
  public void cancel(Order o) { o.close(); repository.save(o); }
  public List<Order> all() { return repository.loadAll(); }
}
`,
	"src/main/java/com/shop/store/OrderRepository.java": `package com.shop.store;

import com.shop.model.Order;

public class OrderRepository {
  public Order load(long id) { return new Order(id); }
  public java.util.List<Order> loadAll() { return null; }
  public void save(Order o) {}
}
`,
	"src/main/java/com/shop/model/Order.java": `package com.shop.model;

public class Order extends Base implements Comparable<Order> {
  public Order(long id) { super(); }
  public java.util.List<Item> getItems() { return null; }
  public State getState() { return null; }
  public void close() { touch(); }
  public double total() { return 0; }
}
`,
	"src/main/java/com/shop/model/Base.java": `package com.shop.model;

public abstract class Base {
  protected void touch() {}
}
`,
	"src/main/java/com/shop/model/Item.java": `package com.shop.model;

public class Item {
  public void check() {}
}
`,
	"src/main/java/com/shop/App.java": `package com.shop;

import com.shop.service.OrderService;

public class App {
  public static void main(String[] args) {
    new OrderService().all();
  }
}
`,
	"src/test/java/com/shop/service/OrderServiceTest.java": `package com.shop.service;

import org.junit.jupiter.api.Test;

class OrderServiceTest {
  @Test
  void findsOrders() {
    new OrderService().find(1);
  }
}
`,
	"web/orders.ts": `export const cancel = (id: string) => fetch(` + "`/api/orders/${id}/cancel`" + `, { method: "POST" });
`,
}

func TestJavaProject(t *testing.T) {
	g := link(t, springProject)
	web := "src/main/java/com/shop/web/OrderController.java"
	service := "src/main/java/com/shop/service/OrderService.java#OrderService."
	for _, tt := range []struct {
		file, source string
		want         []string
	}{
		{web, "OrderController.one", []string{service + "find", "src/main/java/com/shop/model/Order.java#Order.getItems",
			"src/main/java/com/shop/model/Item.java#Item.check loop"}},
		{web, "OrderController.cancel", []string{service + "find", "src/main/java/com/shop/model/Order.java#Order.getState",
			service + "cancel if case OPEN", "src/main/java/com/shop/web/OrderController.java#OrderController.log if no other case matches",
			service + "all", "src/main/java/com/shop/model/Item.java#Item.check callback possible", "java.util.List.forEach",
			service + "all", "java.util.List.stream", "src/main/java/com/shop/model/Order.java#Order.total callback possible",
			"java.util.List.stream().map"}},
		{"src/main/java/com/shop/service/OrderService.java", "OrderService.cancel", []string{
			"src/main/java/com/shop/model/Order.java#Order.close", "src/main/java/com/shop/store/OrderRepository.java#OrderRepository.save"}},
		{"src/main/java/com/shop/model/Order.java", "Order.close", []string{"src/main/java/com/shop/model/Base.java#Base.touch"}},
		{"src/main/java/com/shop/store/OrderRepository.java", "OrderRepository.load", []string{"src/main/java/com/shop/model/Order.java#Order.Order"}},
		{"src/main/java/com/shop/App.java", "App.main", []string{"src/main/java/com/shop/service/OrderService.java#OrderService", service + "all"}},
		{"web/orders.ts", "cancel", []string{web + "#route POST /api/orders/{id}/cancel possible"}},
		{web, "route GET /api/orders/{id}", []string{web + "#OrderController.one"}},
	} {
		if got := calls(g[tt.file], "r:"+tt.file+"#"+tt.source); !slices.Equal(got, tt.want) {
			t.Errorf("%s calls\n got %q\nwant %q", tt.source, got, tt.want)
		}
	}
	nodes := map[string]store.Node{}
	for _, fg := range g {
		for _, n := range fg.Nodes {
			nodes[n.QualifiedName] = n
		}
	}
	for name, want := range map[string]string{"OrderController": "The order endpoints.", "OrderController.one": "Finds one order."} {
		if nodes[name].Doc != want {
			t.Errorf("%s doc %q, want %q", name, nodes[name].Doc, want)
		}
	}
	for name, entry := range map[string]string{"App.main": "main", "OrderServiceTest.findsOrders": "test", "OrderController.one": "route"} {
		if nodes[name].Entry != entry {
			t.Errorf("%s entry %q, want %q", name, nodes[name].Entry, entry)
		}
	}
	if !hasEdge(g["src/main/java/com/shop/model/Order.java"], "r:src/main/java/com/shop/model/Order.java#Order", Extends, "r:src/main/java/com/shop/model/Base.java#Base") {
		t.Error("Order does not extend Base")
	}
	// import com.shop.service.OrderService loads that one file; com.shop.model.* the package.
	var imports []string
	for _, e := range g[web].Edges {
		if e.Relation == store.Imports {
			imports = append(imports, e.Target)
		}
	}
	slices.Sort(imports)
	if want := []string{"r:src/main/java/com/shop/model/Base.java", "r:src/main/java/com/shop/model/Item.java",
		"r:src/main/java/com/shop/model/Order.java", "r:src/main/java/com/shop/service/OrderService.java"}; !slices.Equal(imports, want) {
		t.Errorf("imports %q, want %q", imports, want)
	}
}
